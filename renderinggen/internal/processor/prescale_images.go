package processor

import (
	"context"
	"fmt"
	"image"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/overlay"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/processor/prescale"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/storage"
)

// prescaleMaxDimension is the global ceiling for a still image on the
// certified overlay path. A layer's fitted display box can lower the bound
// through imageDisplayBound; no image above 2048 reaches Chronon.
const prescaleMaxDimension = 2048

// prescaleWorkers bounds the decode+resize fan-out. The work is CPU-bound and
// each item holds a full decoded image (~24 MB at 2048x2048 RGBA), so a
// machine-wide fan-out would trade one serial bottleneck for an RSS spike.
// Four covers the common 3-8 unique stills per overlay without exceeding the
// prepare lane's memory budget.
const prescaleWorkers = 4

// prescaledImage is one display-bound derivative created from a materialized
// source. The source file is never modified: Path is a new workspace file and
// Hash is the SHA-256 of the derivative bytes.
type prescaledImage struct {
	OriginalPath  string
	Path          string
	Hash          string
	OriginalBytes int64
	Bytes         int
	OriginalW     int
	OriginalH     int
	Width         int
	Height        int
	Data          []byte
	Cached        bool
}

// prescalePlanImages replaces every oversized still-image layer with a
// display-bound derivative and returns the files it created. The caller owns
// publishing those bytes under their new content address and updating the
// prepared-package manifest.
//
// cacheDir, when non-empty, stores the derivative under a key derived from the
// source content hash and the display bound. A later job with the same source
// links the cached bytes instead of decoding the original again.
//
// Map rasters are deliberately excluded: their declared georeferenced size is
// part of the map contract and validateMapRasterAssets hashes the exact PNG
// dimensions. A map raster that is also referenced by a normal image layer is
// excluded for the same reason.
func prescalePlanImages(root string, plan *overlay.Plan, cacheDir string, sourceHashes map[string]string) ([]prescaledImage, error) {
	if plan == nil {
		return nil, nil
	}
	mapAssets := collectMapAssets(plan)
	bounds := imagePrescaleBounds(plan, mapAssets)
	order := orderedPrescaleAssets(plan, mapAssets)
	results, out, err := runImagePrescales(root, order, bounds, cacheDir, sourceHashes)
	if err != nil {
		return nil, err
	}
	applyPrescaledImagePaths(plan, results)
	return out, nil
}

type prescaleResult struct {
	image prescaledImage
	ok    bool
	err   error
}

func collectMapAssets(plan *overlay.Plan) map[string]struct{} {
	mapAssets := make(map[string]struct{})
	for _, layer := range plan.Layers {
		if layer.MapRasterWidth <= 0 && layer.MapRasterHeight <= 0 {
			continue
		}
		if asset := layerImageAsset(layer); asset != "" {
			mapAssets[asset] = struct{}{}
		}
	}
	return mapAssets
}

// Chronon bounds its runtime copy by 2x the layer's fitted display box
// (clamped to [512, 2048]). Match that bound exactly so the derivative
// is neither larger than the sampler can read nor smaller than the
// renderer's own cap. An intrinsic-size layer has no declared box and
// keeps the global 2048 cap.
func imagePrescaleBounds(plan *overlay.Plan, mapAssets map[string]struct{}) map[string]int {
	bounds := make(map[string]int)
	for _, layer := range plan.Layers {
		if layer.Type != "image" {
			continue
		}
		asset := layerImageAsset(layer)
		if asset == "" {
			continue
		}
		if _, isMap := mapAssets[asset]; isMap {
			continue
		}
		if bound := imageDisplayBound(layer); bound > bounds[asset] {
			bounds[asset] = bound
		}
	}
	return bounds
}

// Collect the unique assets in first-appearance order: the layer walk below
// must stay deterministic, while the decode/resize of independent stills can
// run concurrently. Duplicated assets are decoded once and shared.
func orderedPrescaleAssets(plan *overlay.Plan, mapAssets map[string]struct{}) []string {
	var order []string
	seen := make(map[string]struct{})
	for i := range plan.Layers {
		layer := &plan.Layers[i]
		if layer.Type != "image" {
			continue
		}
		asset := layerImageAsset(*layer)
		if asset == "" {
			continue
		}
		if _, isMap := mapAssets[asset]; isMap {
			continue
		}
		if _, ok := seen[asset]; ok {
			continue
		}
		seen[asset] = struct{}{}
		order = append(order, asset)
	}
	return order
}

func runImagePrescales(root string, order []string, bounds map[string]int, cacheDir string, sourceHashes map[string]string) (map[string]prescaleResult, []prescaledImage, error) {
	results := make(map[string]prescaleResult, len(order))
	var mu sync.Mutex
	var wg sync.WaitGroup
	workers := prescaleWorkers
	if len(order) < workers {
		workers = len(order)
	}
	sem := make(chan struct{}, workers)
	for _, asset := range order {
		wg.Add(1)
		go func(asset string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			image, ok, err := prescaleOneImage(root, asset, bounds[asset], cacheDir, sourceHashes[asset])
			mu.Lock()
			results[asset] = prescaleResult{image: image, ok: ok, err: err}
			mu.Unlock()
		}(asset)
	}
	wg.Wait()

	// Errors are reported in the deterministic first-appearance order, not by
	// whichever goroutine happened to finish first.
	out := make([]prescaledImage, 0, len(order))
	for _, asset := range order {
		result := results[asset]
		if result.err != nil {
			return nil, nil, result.err
		}
		if result.ok {
			out = append(out, result.image)
		}
	}
	return results, out, nil
}

func applyPrescaledImagePaths(plan *overlay.Plan, results map[string]prescaleResult) {
	for i := range plan.Layers {
		layer := &plan.Layers[i]
		if layer.Type != "image" {
			continue
		}
		field := &layer.Asset
		asset := layer.Asset
		if asset == "" {
			field = &layer.Source
			asset = layer.Source
		}
		if asset == "" {
			continue
		}
		if result, ok := results[asset]; ok && result.ok {
			*field = result.image.Path
		}
	}
}

func layerImageAsset(layer overlay.Layer) string {
	if layer.Asset != "" {
		return layer.Asset
	}
	return layer.Source
}

// imageDisplayBound mirrors LayerBuilder::image: 2x the longest fitted box
// side, clamped to [512, 2048]. The global cap applies when the layer has no
// declared box (intrinsic sizing).
//
// image-focus-reveal is a hold/focus preset: the image is shown at the box
// size, not zoomed to 2x. Prescaling it to 1x removes a redundant 2x texture
// upload without changing the visible resolution. Other image motions keep
// the 2x sampler headroom.
func imageDisplayBound(layer overlay.Layer) int {
	displayExtent := 0.0
	if len(layer.Size) >= 2 {
		displayExtent = math.Max(layer.Size[0], layer.Size[1])
	}
	if displayExtent <= 0 {
		return prescaleMaxDimension
	}
	factor := 2.0
	// Preset ids appear both hyphenated (the semantic item id) and
	// underscored (the catalog id); normalize both spellings.
	normalizedID := strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(layer.ID))
	if strings.Contains(normalizedID, "imagefocusreveal") {
		factor = 1.0
	}
	bound := int(math.Round(displayExtent * factor))
	if bound < 512 {
		bound = 512
	}
	if bound > prescaleMaxDimension {
		bound = prescaleMaxDimension
	}
	return bound
}

// prescaleOneImage creates a separate derivative; it never overwrites the
// materialized source. The source may be a hard link into the content-addressed
// cache, so an in-place resize would corrupt the cache.
func prescaleOneImage(root, logicalPath string, maxDimension int, cacheDir, sourceHash string) (prescaledImage, bool, error) {
	sourcePath := filepath.Join(root, filepath.FromSlash(logicalPath))
	source, err := os.Open(sourcePath)
	if err != nil {
		return prescaledImage{}, false, fmt.Errorf("processor: prescale image %q: %w", logicalPath, err)
	}
	config, format, configErr := image.DecodeConfig(source)
	closeErr := source.Close()
	if configErr != nil {
		return prescaledImage{}, false, fmt.Errorf("processor: prescale image %q decode config: %w", logicalPath, configErr)
	}
	if closeErr != nil {
		return prescaledImage{}, false, fmt.Errorf("processor: prescale image %q close: %w", logicalPath, closeErr)
	}
	if config.Width <= maxDimension && config.Height <= maxDimension {
		return prescaledImage{}, false, nil
	}
	if format != "jpeg" && format != "png" {
		return prescaledImage{}, false, fmt.Errorf(
			"processor: prescale image %q is %s at %dx%d; only JPEG and PNG can be pre-scaled",
			logicalPath, format, config.Width, config.Height)
	}

	width, height := displayBoundSize(config.Width, config.Height, maxDimension)
	base := strings.TrimSuffix(path.Base(logicalPath), path.Ext(logicalPath))
	derivedPath := path.Join("assets", "prescaled", storage.Hash([]byte(logicalPath))[:16], base+prescaleExtension(format))
	destination := filepath.Join(root, filepath.FromSlash(derivedPath))
	info, err := os.Stat(sourcePath)
	if err != nil {
		return prescaledImage{}, false, fmt.Errorf("processor: prescale image %q source stat: %w", logicalPath, err)
	}

	if cacheDir != "" && sourceHash != "" {
		cachePath := prescaledCachePath(cacheDir, sourceHash, maxDimension, format)
		if data, ok := loadPrescaledCache(cachePath, width, height); ok {
			if err := writeAtomicFile(destination, data); err != nil {
				return prescaledImage{}, false, fmt.Errorf("processor: prescale image %q install cached: %w", logicalPath, err)
			}
			return prescaledImage{
				OriginalPath: logicalPath, Path: derivedPath, Hash: storage.Hash(data),
				OriginalBytes: info.Size(), Bytes: len(data),
				OriginalW: config.Width, OriginalH: config.Height, Width: width, Height: height,
				Data: data, Cached: true,
			}, true, nil
		}
	}

	source, err = os.Open(sourcePath)
	if err != nil {
		return prescaledImage{}, false, fmt.Errorf("processor: prescale image %q open: %w", logicalPath, err)
	}
	decoded, _, decodeErr := image.Decode(source)
	closeErr = source.Close()
	if decodeErr != nil {
		return prescaledImage{}, false, fmt.Errorf("processor: prescale image %q decode: %w", logicalPath, decodeErr)
	}
	if closeErr != nil {
		return prescaledImage{}, false, fmt.Errorf("processor: prescale image %q close: %w", logicalPath, closeErr)
	}

	scaled := resizeAreaAverage(decoded, width, height)
	data, _, err := encodePrescaled(scaled, format)
	if err != nil {
		return prescaledImage{}, false, fmt.Errorf("processor: prescale image %q encode: %w", logicalPath, err)
	}
	if cacheDir != "" && sourceHash != "" {
		cachePath := prescaledCachePath(cacheDir, sourceHash, maxDimension, format)
		// A cache write failure must not fail a render that already has the
		// bytes in memory; the next job simply pays the cold path again.
		_ = writeAtomicFile(cachePath, data)
	}
	if err := writeAtomicFile(destination, data); err != nil {
		return prescaledImage{}, false, fmt.Errorf("processor: prescale image %q install: %w", logicalPath, err)
	}
	return prescaledImage{
		OriginalPath: logicalPath, Path: derivedPath, Hash: storage.Hash(data),
		OriginalBytes: info.Size(), Bytes: len(data),
		OriginalW: config.Width, OriginalH: config.Height, Width: width, Height: height,
		Data: data,
	}, true, nil
}

func prescaleExtension(format string) string { return prescale.Extension(format) }

func prescaledCachePath(cacheDir, sourceHash string, maxDimension int, format string) string {
	return prescale.CachePath(cacheDir, sourceHash, maxDimension, format)
}

func loadPrescaledCache(cachePath string, width, height int) ([]byte, bool) {
	return prescale.LoadCache(cachePath, width, height)
}

func writeAtomicFile(path string, data []byte) error {
	return prescale.WriteAtomicFile(path, data)
}

func displayBoundSize(width, height, maxDimension int) (int, int) {
	return prescale.DisplayBoundSize(width, height, maxDimension)
}

func resizeAreaAverage(source image.Image, width, height int) *image.NRGBA {
	return prescale.ResizeAreaAverage(source, width, height)
}

func encodePrescaled(source image.Image, format string) ([]byte, string, error) {
	return prescale.Encode(source, format)
}

func (p *Processor) applyPrescaledImages(ctx context.Context, st *prepareState, images []prescaledImage) error {
	if len(images) == 0 {
		return nil
	}
	if p.store == nil {
		return fmt.Errorf("processor: prescaled images require a content store")
	}
	// Derivatives are independent content addresses. Publishing them one at a
	// time serialized HTTP + hash + fsync per image on the prepare lane even
	// when four were decoded concurrently a few lines above. The alias merge
	// below stays sequential because it mutates shared package state.
	publishErrs := make([]error, len(images))
	workers := prescaleWorkers
	if len(images) < workers {
		workers = len(images)
	}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for index, image := range images {
		wg.Add(1)
		go func(index int, image prescaledImage) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if err := p.store.Put(ctx, image.Hash, image.Data); err != nil {
				publishErrs[index] = fmt.Errorf("processor: publish prescaled image %q: %w", image.Path, err)
			}
		}(index, image)
	}
	wg.Wait()
	for _, err := range publishErrs {
		if err != nil {
			return err
		}
	}
	for _, image := range images {
		aliases := map[string]struct{}{image.OriginalPath: {}}
		if original, ok := st.renamed[image.OriginalPath]; ok {
			aliases[original] = struct{}{}
		}
		st.compiledAssets = replaceCompiledAsset(st.compiledAssets, aliases, overlay.Asset{
			Hash: image.Hash, LogicalPath: image.Path,
		})
		st.assets = appendAssetRefIfMissing(st.assets, queue.AssetRef{
			Hash: image.Hash, LogicalPath: image.Path,
		})
	}
	st.packageStale = true
	return nil
}

func replaceCompiledAsset(assets []overlay.Asset, aliases map[string]struct{}, replacement overlay.Asset) []overlay.Asset {
	out := make([]overlay.Asset, 0, len(assets)+1)
	replaced := false
	for _, asset := range assets {
		if _, ok := aliases[asset.LogicalPath]; ok {
			if !replaced {
				out = append(out, replacement)
				replaced = true
			}
			continue
		}
		out = append(out, asset)
	}
	if !replaced {
		out = append(out, replacement)
	}
	return out
}

func appendAssetRefIfMissing(assets []queue.AssetRef, add queue.AssetRef) []queue.AssetRef {
	for _, asset := range assets {
		if asset.LogicalPath == add.LogicalPath {
			return assets
		}
	}
	return append(assets, add)
}
