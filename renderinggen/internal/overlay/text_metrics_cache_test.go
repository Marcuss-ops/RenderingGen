package overlay

import (
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"golang.org/x/image/font/sfnt"
)

func TestCaptionFontCacheConcurrentLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing-font.ttf")
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := captionFont(path); got != nil {
				t.Errorf("missing font returned non-nil")
			}
		}()
	}
	wg.Wait()
	if _, ok := captionFontMetrics.fonts[path]; !ok {
		t.Fatal("negative result was not cached")
	}
}

func TestCaptionFontCacheIsBounded(t *testing.T) {
	captionFontMetrics.mu.Lock()
	captionFontMetrics.fonts = map[string]*sfnt.Font{}
	captionFontMetrics.mu.Unlock()
	t.Cleanup(func() {
		captionFontMetrics.mu.Lock()
		captionFontMetrics.fonts = map[string]*sfnt.Font{}
		captionFontMetrics.mu.Unlock()
	})
	dir := t.TempDir()
	for i := 0; i < captionFontCacheLimit+16; i++ {
		captionFont(filepath.Join(dir, strconv.Itoa(i)+".ttf"))
	}
	captionFontMetrics.mu.Lock()
	defer captionFontMetrics.mu.Unlock()
	if len(captionFontMetrics.fonts) > captionFontCacheLimit {
		t.Fatalf("cache size %d exceeds limit %d", len(captionFontMetrics.fonts), captionFontCacheLimit)
	}
}
