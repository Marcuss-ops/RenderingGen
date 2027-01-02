package overlay

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// source_motion.go compiles the per-clip entrance/exit movement contract.
//
// The movement is expressed as Chronon position_x/position_y tracks on the
// source video layer. Chronon adds component-track values to the layer's base
// position, but its typed sampler interpolates component tracks linearly and
// ignores the track easing, so the easing curve is baked into per-frame keys
// and every track declares linear easing (the same approach as pan_strip.go).
//
// The source frame, drop shadow (style on the source layer), perimeter stroke
// (`source__stroke`) and a foreground-scoped grid (`clip__grid`) follow the
// clip. The background, editorial overlays, subtitles and watermark stay still.
// No layer duration changes: the timeline and audio sync are untouched.

const (
	clipMotionDefaultEntranceMS = 400
	clipMotionDefaultExitMS     = 350
	clipMotionMinDurationMS     = 1
	clipMotionMaxDurationMS     = 2000
)

var clipMotionEasings = map[string]func(t float64) float64{
	"linear":   func(t float64) float64 { return t },
	"in_quad":  func(t float64) float64 { return t * t },
	"out_quad": func(t float64) float64 { return 1 - (1-t)*(1-t) },
	"in_out_quad": func(t float64) float64 {
		if t < 0.5 {
			return 2 * t * t
		}
		return 1 - math.Pow(-2*t+2, 2)/2
	},
	"in_cubic":  func(t float64) float64 { return t * t * t },
	"out_cubic": func(t float64) float64 { return 1 - math.Pow(1-t, 3) },
	"in_out_cubic": func(t float64) float64 {
		if t < 0.5 {
			return 4 * t * t * t
		}
		return 1 - math.Pow(-2*t+2, 3)/2
	},
	"in_expo": func(t float64) float64 {
		if t <= 0 {
			return 0
		}
		return math.Pow(2, 10*t-10)
	},
	"out_expo": func(t float64) float64 {
		if t >= 1 {
			return 1
		}
		return 1 - math.Pow(2, -10*t)
	},
	"in_out_expo": func(t float64) float64 {
		if t <= 0 {
			return 0
		}
		if t >= 1 {
			return 1
		}
		if t < 0.5 {
			return math.Pow(2, 20*t-10) / 2
		}
		return (2 - math.Pow(2, -20*t+10)) / 2
	},
	"in_sine":     func(t float64) float64 { return 1 - math.Cos(t*math.Pi/2) },
	"out_sine":    func(t float64) float64 { return math.Sin(t * math.Pi / 2) },
	"in_out_sine": func(t float64) float64 { return -(math.Cos(math.Pi*t) - 1) / 2 },
}

// resolvedClipMotionPhase is one validated motion phase.
type resolvedClipMotionPhase struct {
	active         bool
	kind           string
	direction      string
	durationFrames int64
	ease           func(float64) float64
}

func (p resolvedClipMotionPhase) slides() bool {
	return p.kind == "slide" || p.kind == "slide_fade"
}

// fadesOpacity reports whether the phase drives the layer opacity with its
// progress (so the clip is hidden at the away end of the motion).
func (p resolvedClipMotionPhase) fadesOpacity() bool {
	switch p.kind {
	case "slide_fade", "zoom_in", "rotate", "blur_fade":
		return true
	}
	return false
}

// scaleAway returns the scale factor of the away state for scale gestures.
func (p resolvedClipMotionPhase) scaleAway() (float64, bool) {
	switch p.kind {
	case "zoom_in":
		return clipMotionZoomAwayScale, true
	case "pop":
		return 0.0, true
	}
	return 1, false
}

func (p resolvedClipMotionPhase) rotates() bool { return p.kind == "rotate" }
func (p resolvedClipMotionPhase) blurs() bool   { return p.kind == "blur_fade" }
func (p resolvedClipMotionPhase) wipes() bool   { return p.kind == "wipe" }

const (
	clipMotionZoomAwayScale = 0.86
	clipMotionRotateDegrees = 8.0
	clipMotionBlurRadiusPX  = 24.0
)

// validateSemanticClipMotion validates the closed vocabulary of the motion
// block before any frames are generated. A declared block must be complete
// enough to compile; "none" turns a phase off without requiring a direction.
func validateSemanticClipMotion(m *semanticClipMotion) error {
	if m == nil {
		return nil
	}
	if m.Entrance == nil && m.Exit == nil {
		return fmt.Errorf("motion requires entrance or exit")
	}
	if err := validateSemanticClipMotionPhase(m.Entrance, "motion.entrance", true); err != nil {
		return err
	}
	return validateSemanticClipMotionPhase(m.Exit, "motion.exit", false)
}

func validateSemanticClipMotionPhase(phase *semanticClipMotionPhase, label string, entrance bool) error {
	if phase == nil {
		return nil
	}
	typ := strings.TrimSpace(strings.ToLower(phase.Type))
	if typ == "" {
		typ = "slide"
	}
	switch typ {
	case "none":
		return nil
	case "slide", "slide_fade", "zoom_in", "pop", "rotate", "blur_fade", "wipe":
	default:
		return fmt.Errorf("%s type %q is not supported", label, phase.Type)
	}
	direction := strings.TrimSpace(strings.ToLower(phase.Direction))
	needsDirection := typ == "slide" || typ == "slide_fade" || typ == "wipe"
	if direction == "" && !needsDirection {
		// zoom_in pop rotate blur_fade are centred gestures: direction is
		// optional and ignored when supplied.
	} else {
		switch direction {
		case "left", "right", "top", "bottom":
		default:
			return fmt.Errorf("%s direction %q is not supported", label, phase.Direction)
		}
	}
	if phase.DurationMS != 0 && (phase.DurationMS < clipMotionMinDurationMS || phase.DurationMS > clipMotionMaxDurationMS) {
		return fmt.Errorf("%s duration_ms %d must be within [%d,%d]", label, phase.DurationMS, clipMotionMinDurationMS, clipMotionMaxDurationMS)
	}
	easing := strings.TrimSpace(strings.ToLower(phase.Easing))
	if easing == "" {
		if entrance {
			easing = "out_cubic"
		} else {
			easing = "in_cubic"
		}
	}
	if _, ok := clipMotionEasings[easing]; !ok {
		return fmt.Errorf("%s easing %q is not supported", label, phase.Easing)
	}
	return nil
}

func resolveClipMotionPhase(phase *semanticClipMotionPhase, entrance bool, fpsNum, fpsDen int) resolvedClipMotionPhase {
	if phase == nil {
		return resolvedClipMotionPhase{}
	}
	typ := strings.TrimSpace(strings.ToLower(phase.Type))
	if typ == "" {
		typ = "slide"
	}
	if typ == "none" {
		return resolvedClipMotionPhase{}
	}
	direction := strings.TrimSpace(strings.ToLower(phase.Direction))
	durationMS := phase.DurationMS
	if durationMS == 0 {
		if entrance {
			durationMS = clipMotionDefaultEntranceMS
		} else {
			durationMS = clipMotionDefaultExitMS
		}
	}
	easing := strings.TrimSpace(strings.ToLower(phase.Easing))
	if easing == "" {
		if entrance {
			easing = "out_cubic"
		} else {
			easing = "in_cubic"
		}
	}
	frames := motionMSFrames(durationMS, fpsNum, fpsDen)
	if frames < 1 {
		frames = 1
	}
	return resolvedClipMotionPhase{
		active:         true,
		kind:           typ,
		direction:      direction,
		durationFrames: frames,
		ease:           clipMotionEasings[easing],
	}
}

// motionMSFrames converts milliseconds to frames with a ceiling so a movement
// never becomes visually shorter than requested.
func motionMSFrames(ms int64, fpsNum, fpsDen int) int64 {
	if ms <= 0 {
		return 0
	}
	if fpsNum <= 0 {
		fpsNum = 30
	}
	if fpsDen <= 0 {
		fpsDen = 1
	}
	num := ms * int64(fpsNum)
	den := int64(1000 * fpsDen)
	if num <= 0 {
		return 0
	}
	return (num + den - 1) / den
}

// clampClipMotionFrames scales entrance and exit down on short clips while
// reserving a readable hold window. The hold is at least one frame and at
// least 20% of the clip; both phases shrink proportionally and at least one
// frame remains when the clip has room for a movement.
func clampClipMotionFrames(entrance, exit, duration int64) (int64, int64) {
	if duration <= 2 {
		return 0, 0
	}
	hold := duration / 5
	if hold < 1 {
		hold = 1
	}
	maxTotal := duration - hold
	if maxTotal > duration-1 {
		maxTotal = duration - 1
	}
	total := entrance + exit
	if total <= maxTotal {
		return entrance, exit
	}
	if maxTotal <= 0 {
		return 0, 0
	}
	if duration < 4 {
		// Not enough frames for both phases and a hold.
		if entrance >= exit {
			return maxTotal, 0
		}
		return 0, maxTotal
	}
	scaledEntrance := entrance * maxTotal / total
	scaledExit := maxTotal - scaledEntrance
	if entrance > 0 && scaledEntrance < 1 {
		scaledEntrance = 1
	}
	if exit > 0 && scaledExit < 1 {
		scaledExit = 1
	}
	if scaledEntrance+scaledExit > maxTotal {
		if scaledEntrance >= scaledExit {
			scaledEntrance = maxTotal - scaledExit
		} else {
			scaledExit = maxTotal - scaledEntrance
		}
	}
	if scaledEntrance < 0 {
		scaledEntrance = 0
	}
	if scaledExit < 0 {
		scaledExit = 0
	}
	return scaledEntrance, scaledExit
}

// clipMotionTravelExtent returns the distance the clip must travel so it is
// fully outside the canvas on the requested side, including frame border,
// stroke and shadow spill (scaled with the foreground layer).
func clipMotionTravelExtent(layer Layer, canvasWidth, canvasHeight, foregroundScale int) (float64, float64) {
	width, height := float64(canvasWidth), float64(canvasHeight)
	if foregroundScale > 0 && foregroundScale < 100 {
		factor := float64(foregroundScale) / 100
		width *= factor
		height *= factor
	}
	scaleX, scaleY := 1.0, 1.0
	if len(layer.Scale) >= 2 {
		scaleX, scaleY = math.Abs(layer.Scale[0]), math.Abs(layer.Scale[1])
		if scaleX <= 0 || !finite(scaleX) {
			scaleX = 1
		}
		if scaleY <= 0 || !finite(scaleY) {
			scaleY = 1
		}
	}
	padX, padY := 0.0, 0.0
	addPadding := func(px, py float64) {
		padX += 2 * px * scaleX
		padY += 2 * py * scaleY
	}
	addShadow := func(shadow *LayerShadow) {
		if shadow == nil {
			return
		}
		blur := shadow.Blur
		if blur < 0 {
			blur = 0
		}
		offsetX, offsetY := 0.0, 0.0
		if len(shadow.Offset) >= 2 {
			offsetX = math.Abs(shadow.Offset[0])
			offsetY = math.Abs(shadow.Offset[1])
		}
		padX += (2*blur + offsetX) * scaleX
		padY += (2*blur + offsetY) * scaleY
	}
	if layer.Style != nil {
		if layer.Style.Background != nil && len(layer.Style.Background.Padding) >= 2 {
			addPadding(layer.Style.Background.Padding[0], layer.Style.Background.Padding[1])
		}
		addShadow(layer.Style.Shadow)
		for i := range layer.Style.Shadows {
			addShadow(&layer.Style.Shadows[i])
		}
	}
	if layer.FrameStroke != nil && layer.FrameStroke.Width > 0 {
		addPadding(layer.FrameStroke.Width, layer.FrameStroke.Width)
	}
	// The clip is centered on the canvas: to leave the canvas completely the
	// offset must cover canvas/2 + box/2 (plus border/stroke/shadow spill).
	// Two extra pixels guarantee a full clear beyond the edge.
	travelX := (float64(canvasWidth)+width+padX)/2 + 2
	travelY := (float64(canvasHeight)+height+padY)/2 + 2
	return travelX, travelY
}

func clipMotionDirectionOffset(direction string, travelX, travelY float64) (float64, float64) {
	switch direction {
	case "left":
		return -travelX, 0
	case "right":
		return travelX, 0
	case "top":
		return 0, -travelY
	case "bottom":
		return 0, travelY
	default:
		return 0, 0
	}
}

// resolvedPlanClipMotion carries the clamped phases and derived frame bounds
// shared by every layer that follows the clip.
type resolvedPlanClipMotion struct {
	entrance  resolvedClipMotionPhase
	exit      resolvedClipMotionPhase
	lastFrame int64
	exitStart int64
}

func resolvePlanClipMotion(motion *semanticClipMotion, fpsNum, fpsDen int, duration int64) (resolvedPlanClipMotion, bool) {
	if motion == nil || duration <= 2 {
		return resolvedPlanClipMotion{}, false
	}
	entrance := resolveClipMotionPhase(motion.Entrance, true, fpsNum, fpsDen)
	exit := resolveClipMotionPhase(motion.Exit, false, fpsNum, fpsDen)
	if !entrance.active && !exit.active {
		return resolvedPlanClipMotion{}, false
	}
	entranceFrames, exitFrames := clampClipMotionFrames(entrance.durationFrames, exit.durationFrames, duration)
	if entranceFrames == 0 {
		entrance.active = false
	} else {
		entrance.durationFrames = entranceFrames
	}
	if exitFrames == 0 {
		exit.active = false
	} else {
		exit.durationFrames = exitFrames
	}
	if !entrance.active && !exit.active {
		return resolvedPlanClipMotion{}, false
	}
	lastFrame := lastValidFrame(duration)
	if lastFrame <= 0 {
		return resolvedPlanClipMotion{}, false
	}
	exitStart := lastFrame - exit.durationFrames
	if exitStart < 0 {
		exitStart = 0
	}
	return resolvedPlanClipMotion{entrance: entrance, exit: exit, lastFrame: lastFrame, exitStart: exitStart}, true
}

// keyFrames returns the sorted keyframe set: both endpoints, every entrance
// frame and every exit frame.
func (m resolvedPlanClipMotion) keyFrames() []int64 {
	frames := map[int64]bool{0: true, m.lastFrame: true}
	if m.entrance.active {
		for f := int64(0); f <= m.entrance.durationFrames && f <= m.lastFrame; f++ {
			frames[f] = true
		}
	}
	if m.exit.active {
		for f := m.exitStart; f <= m.lastFrame; f++ {
			frames[f] = true
		}
	}
	ordered := make([]int64, 0, len(frames))
	for f := range frames {
		ordered = append(ordered, f)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	return ordered
}

// progressAt returns the eased entrance progress (0..1; 1 when the entrance
// phase is inactive) and exit progress (0..1; 0 when inactive).
func (m resolvedPlanClipMotion) progressAt(frame int64) (float64, float64) {
	entranceProgress := 1.0
	if m.entrance.active {
		if frame <= 0 {
			entranceProgress = 0
		} else if frame >= m.entrance.durationFrames {
			entranceProgress = 1
		} else {
			entranceProgress = float64(frame) / float64(m.entrance.durationFrames)
		}
		entranceProgress = m.entrance.ease(entranceProgress)
	}
	exitProgress := 0.0
	if m.exit.active && frame >= m.exitStart {
		if m.exit.durationFrames <= 0 {
			exitProgress = 1
		} else {
			exitProgress = float64(frame-m.exitStart) / float64(m.exit.durationFrames)
		}
		if exitProgress > 1 {
			exitProgress = 1
		}
		exitProgress = m.exit.ease(exitProgress)
	}
	return entranceProgress, exitProgress
}

// clipMotionWipeAnchor returns the axis and the edge sign a wipe phase keeps
// fixed: the reveal starts at the side named by `direction` (left/top grow
// right/down, right/bottom grow left/up).
func clipMotionWipeAnchor(direction string) (string, float64) {
	switch direction {
	case "right":
		return "x", 1
	case "top":
		return "y", -1
	case "bottom":
		return "y", 1
	default: // left
		return "x", -1
	}
}

// clipMotionWipeHalfExtent returns the half box extent of the layer along the
// wipe axis. Every following layer scales about its own centre, so anchoring
// on its own half extent keeps the shared card edge fixed (frame, video and
// stroke keep their existing margins).
func clipMotionWipeHalfExtent(layer Layer, baseScaleX, baseScaleY float64, axis string) float64 {
	if len(layer.Size) < 2 || layer.Size[0] <= 0 || layer.Size[1] <= 0 {
		return 0
	}
	if axis == "y" {
		return layer.Size[1] * baseScaleY * 0.5
	}
	return layer.Size[0] * baseScaleX * 0.5
}

// compileClipMotionAnimation builds the baked per-frame tracks for one layer.
// Scale/rotation tracks carry absolute values, so the layer base scale is part
// of every scale key (the source video keeps its foreground scale while the
// frame/stroke/grid layers keep unit scale). Chronon's compiled (typed) lane
// materialises layer masks only for shapes, so a wipe is expressed as an
// anchored non-uniform scale on the reveal axis plus the matching position
// shift instead of a mask morph.
func compileClipMotionAnimation(layer Layer, resolved resolvedPlanClipMotion, travelX, travelY float64) (*LayerAnimation, error) {
	entrance := resolved.entrance
	exit := resolved.exit
	// Chronon's typed sampler evaluates a video layer's animated matrix from
	// the position tracks alone: without a position track the raw authored
	// position (the top-left corner at -W/2,-H/2) becomes the matrix
	// translation and the video renders one quarter in the top-left corner as
	// soon as any effect is attached to the scene. A video layer therefore
	// always carries position_x/position_y tracks (constant when the motion
	// does not slide), mirroring the slide path that already renders centred.
	entranceWipe := entrance.active && entrance.wipes()
	exitWipe := exit.active && exit.wipes()
	wipes := entranceWipe || exitWipe
	wipeAxis, wipeSign := "x", -1.0
	if wipes {
		direction := exit.direction
		if entranceWipe {
			direction = entrance.direction
		}
		wipeAxis, wipeSign = clipMotionWipeAnchor(direction)
	}
	needsPosition := layer.Type == "video" || (entrance.active && entrance.slides()) || (exit.active && exit.slides()) || wipes
	needsOpacity := (entrance.active && entrance.fadesOpacity()) || (exit.active && exit.fadesOpacity())
	_, entranceScales := entrance.scaleAway()
	_, exitScales := exit.scaleAway()
	needsScale := (entrance.active && entranceScales) || (exit.active && exitScales) || wipes
	needsRotation := (entrance.active && entrance.rotates()) || (exit.active && exit.rotates())
	needsBlur := (entrance.active && entrance.blurs()) || (exit.active && exit.blurs())
	entranceX, entranceY := 0.0, 0.0
	if entrance.active && entrance.slides() {
		entranceX, entranceY = clipMotionDirectionOffset(entrance.direction, travelX, travelY)
	}
	exitX, exitY := 0.0, 0.0
	if exit.active && exit.slides() {
		exitX, exitY = clipMotionDirectionOffset(exit.direction, travelX, travelY)
	}
	baseScaleX, baseScaleY := 1.0, 1.0
	if len(layer.Scale) >= 2 {
		if layer.Scale[0] > 0 && finite(layer.Scale[0]) {
			baseScaleX = layer.Scale[0]
		}
		if layer.Scale[1] > 0 && finite(layer.Scale[1]) {
			baseScaleY = layer.Scale[1]
		}
	}
	wipHalfExtent := 0.0
	if wipes {
		wipHalfExtent = clipMotionWipeHalfExtent(layer, baseScaleX, baseScaleY, wipeAxis)
	}
	ordered := resolved.keyFrames()

	xKeys := make([]AnimationKeyframe, 0, len(ordered))
	yKeys := make([]AnimationKeyframe, 0, len(ordered))
	opacityKeys := make([]AnimationKeyframe, 0, len(ordered))
	scaleXKeys := make([]AnimationKeyframe, 0, len(ordered))
	scaleYKeys := make([]AnimationKeyframe, 0, len(ordered))
	rotationKeys := make([]AnimationKeyframe, 0, len(ordered))
	blurKeys := make([]AnimationKeyframe, 0, len(ordered))
	for _, frame := range ordered {
		entranceProgress, exitProgress := resolved.progressAt(frame)
		wipeProgress := 1.0
		if entranceWipe {
			wipeProgress *= entranceProgress
		}
		if exitWipe {
			wipeProgress *= 1 - exitProgress
		}
		if needsPosition {
			dx := entranceX*(1-entranceProgress) + exitX*exitProgress
			dy := entranceY*(1-entranceProgress) + exitY*exitProgress
			if wipes {
				// Keep the reveal-side edge fixed while the layer scales
				// down/up on the wipe axis.
				wipeShift := wipeSign * wipHalfExtent * (1 - wipeProgress)
				if wipeAxis == "x" {
					dx += wipeShift
				} else {
					dy += wipeShift
				}
			}
			if !finite(dx) || !finite(dy) {
				return nil, fmt.Errorf("motion produced a non-finite offset")
			}
			xKeys = append(xKeys, AnimationKeyframe{Frame: frame, Value: dx})
			yKeys = append(yKeys, AnimationKeyframe{Frame: frame, Value: dy})
		}
		if needsOpacity {
			opacity := 1.0
			if entrance.active && entrance.fadesOpacity() {
				opacity *= entranceProgress
			}
			if exit.active && exit.fadesOpacity() {
				opacity *= 1 - exitProgress
			}
			opacityKeys = append(opacityKeys, AnimationKeyframe{Frame: frame, Value: opacity})
		}
		if needsScale {
			visual := 1.0
			if entrance.active {
				if away, ok := entrance.scaleAway(); ok {
					visual *= 1 - (1-entranceProgress)*(1-away)
				}
			}
			if exit.active {
				if away, ok := exit.scaleAway(); ok {
					visual *= 1 - exitProgress*(1-away)
				}
			}
			axisX, axisY := visual, visual
			if wipes {
				if wipeAxis == "x" {
					axisX *= wipeProgress
				} else {
					axisY *= wipeProgress
				}
			}
			if !finite(axisX) || !finite(axisY) {
				return nil, fmt.Errorf("motion produced a non-finite scale")
			}
			scaleXKeys = append(scaleXKeys, AnimationKeyframe{Frame: frame, Value: baseScaleX * axisX})
			scaleYKeys = append(scaleYKeys, AnimationKeyframe{Frame: frame, Value: baseScaleY * axisY})
		}
		if needsRotation {
			degrees := 0.0
			if entrance.active && entrance.rotates() {
				degrees += -clipMotionRotateDegrees * (1 - entranceProgress)
			}
			if exit.active && exit.rotates() {
				degrees += clipMotionRotateDegrees * exitProgress
			}
			rotationKeys = append(rotationKeys, AnimationKeyframe{Frame: frame, Value: degrees})
		}
		if needsBlur {
			radius := 0.0
			if entrance.active && entrance.blurs() {
				radius = math.Max(radius, clipMotionBlurRadiusPX*(1-entranceProgress))
			}
			if exit.active && exit.blurs() {
				radius = math.Max(radius, clipMotionBlurRadiusPX*exitProgress)
			}
			blurKeys = append(blurKeys, AnimationKeyframe{Frame: frame, Value: radius})
		}
	}

	tracks := make([]AnimationTrack, 0, 7)
	if needsPosition {
		tracks = append(tracks,
			AnimationTrack{Property: "position_x", Easing: "linear", Keyframes: xKeys},
			AnimationTrack{Property: "position_y", Easing: "linear", Keyframes: yKeys},
		)
	}
	if needsOpacity {
		tracks = append(tracks, AnimationTrack{Property: "opacity", Easing: "linear", Keyframes: opacityKeys})
	}
	if needsScale {
		tracks = append(tracks,
			AnimationTrack{Property: "scale_x", Easing: "linear", Keyframes: scaleXKeys},
			AnimationTrack{Property: "scale_y", Easing: "linear", Keyframes: scaleYKeys},
		)
	}
	if needsRotation {
		tracks = append(tracks, AnimationTrack{Property: "rotation_z", Easing: "linear", Keyframes: rotationKeys})
	}
	if needsBlur {
		tracks = append(tracks, AnimationTrack{Property: "blur", Easing: "linear", Keyframes: blurKeys})
	}
	if len(tracks) == 0 {
		return nil, nil
	}
	return &LayerAnimation{Tracks: tracks}, nil
}

// shiftAnimationPosition returns a clone of animation whose position_x/
// position_y keyframes are offset by (dx, dy). Chronon's animated video layers
// evaluate tracks against the authored top-left position (layer.position),
// while a still video layer is centred by half its box; shifting the track
// values by the box half keeps the video centred at hold and aligned with the
// stroke/grid tracks. Shape/color tracks use the authored base directly.
func shiftAnimationPosition(animation *LayerAnimation, dx, dy float64) *LayerAnimation {
	out := cloneLayerAnimation(animation)
	if out == nil || (dx == 0 && dy == 0) {
		return out
	}
	for i := range out.Tracks {
		shift := 0.0
		switch out.Tracks[i].Property {
		case "position_x":
			shift = dx
		case "position_y":
			shift = dy
		default:
			continue
		}
		for j := range out.Tracks[i].Keyframes {
			if value, ok := out.Tracks[i].Keyframes[j].Value.(float64); ok {
				out.Tracks[i].Keyframes[j].Value = value + shift
			}
		}
	}
	return out
}

// lowerSourceFrameToAnimatedLayer moves the source card border/shadow off the
// media layer's style.background onto a sibling color layer. Chronon
// materialises a media style.background as a plate that copies only whole-
// vector position/rotation/scale tracks, not component position_x/position_y
// tracks, so leaving the border on the media layer would leave the frame and
// shadow behind while the clip moves. As a sibling layer it carries the same
// motion tracks and stays aligned with the clip.
func lowerSourceFrameToAnimatedLayer(plan *Plan, sourceIndex int) (int, error) {
	source := &plan.Layers[sourceIndex]
	if source.Style == nil || source.Style.Background == nil {
		return sourceIndex, nil
	}
	background := *source.Style.Background
	if len(source.Size) < 2 || source.Size[0] <= 0 || source.Size[1] <= 0 {
		return sourceIndex, fmt.Errorf("source motion requires a resolved source box")
	}
	scaleX, scaleY := 1.0, 1.0
	if len(source.Scale) >= 2 {
		scaleX, scaleY = math.Abs(source.Scale[0]), math.Abs(source.Scale[1])
		if scaleX <= 0 || !finite(scaleX) {
			scaleX = 1
		}
		if scaleY <= 0 || !finite(scaleY) {
			scaleY = 1
		}
	}
	paddingX, paddingY := 0.0, 0.0
	if len(background.Padding) >= 2 {
		paddingX, paddingY = background.Padding[0], background.Padding[1]
	}
	cardW := source.Size[0]*scaleX + 2*paddingX
	cardH := source.Size[1]*scaleY + 2*paddingY
	if !(cardW > 0) || !(cardH > 0) {
		return sourceIndex, fmt.Errorf("source frame has a non-positive card box")
	}
	centerX, centerY := 0.0, 0.0
	if len(source.Position) >= 2 {
		centerX = source.Position[0] + source.Size[0]*0.5
		centerY = source.Position[1] + source.Size[1]*0.5
	}
	color, err := parseHexColor(background.Color)
	if err != nil {
		return sourceIndex, fmt.Errorf("source frame color: %w", err)
	}
	opacity := 1.0
	if background.Opacity != nil {
		opacity = *background.Opacity
	}
	color[3] *= opacity
	radius := background.Radius
	if radius > math.Min(cardW, cardH)*0.5 {
		radius = math.Min(cardW, cardH) * 0.5
	}
	frame := Layer{
		ID:             "source__frame",
		Type:           "color",
		Size:           []float64{cardW, cardH},
		Position:       []float64{centerX, centerY},
		Radius:         radius,
		Color:          color,
		ScreenSpace:    true,
		StartFrame:     source.StartFrame,
		DurationFrames: source.DurationFrames,
		Opacity:        source.Opacity,
	}
	if source.Style.Shadow != nil || len(source.Style.Shadows) > 0 {
		frame.Style = &LayerStyle{Shadow: source.Style.Shadow, Shadows: append([]LayerShadow(nil), source.Style.Shadows...)}
	}
	source.Style = nil
	expanded := make([]Layer, 0, len(plan.Layers)+1)
	expanded = append(expanded, plan.Layers[:sourceIndex]...)
	expanded = append(expanded, frame)
	expanded = append(expanded, plan.Layers[sourceIndex:]...)
	plan.Layers = expanded
	return sourceIndex + 1, nil
}

func cloneLayerAnimation(animation *LayerAnimation) *LayerAnimation {
	if animation == nil {
		return nil
	}
	out := &LayerAnimation{}
	for _, track := range animation.Tracks {
		cloned := track
		cloned.Keyframes = append([]AnimationKeyframe(nil), track.Keyframes...)
		out.Tracks = append(out.Tracks, cloned)
	}
	return out
}

func attachLayerAnimation(layer *Layer, animation *LayerAnimation) error {
	if animation == nil || len(animation.Tracks) == 0 {
		return nil
	}
	if layer.Animation == nil {
		layer.Animation = animation
		return nil
	}
	seen := make(map[string]bool, len(layer.Animation.Tracks))
	for _, track := range layer.Animation.Tracks {
		seen[track.Property] = true
	}
	for _, track := range animation.Tracks {
		if seen[track.Property] {
			return fmt.Errorf("layer %q already has a %s animation track", layer.ID, track.Property)
		}
		layer.Animation.Tracks = append(layer.Animation.Tracks, track)
		seen[track.Property] = true
	}
	return nil
}

// ensureMotionBlurEffect gives a layer the Gaussian blur effect the animated
// blur track writes into. Chronon's blur track updates only an existing
// BlurParams effect; without the effect the radius would be ignored.
func ensureMotionBlurEffect(layer *Layer, animation *LayerAnimation) {
	if animation == nil {
		return
	}
	hasBlurTrack := false
	for _, track := range animation.Tracks {
		if track.Property == "blur" {
			hasBlurTrack = true
			break
		}
	}
	if !hasBlurTrack {
		return
	}
	for _, effect := range layer.Effects {
		if effect.Type == "gaussian_blur" {
			return
		}
	}
	layer.Effects = append(layer.Effects, LayerEffect{
		Type:   "gaussian_blur",
		Params: map[string]any{"radius": 0.0},
	})
}

// applyPlanSourceMotion validates and compiles src.Motion onto the source
// layer after final durations are known. It then mirrors the tracks onto
// the perimeter stroke and a foreground-scoped clip grid.
func applyPlanSourceMotion(plan *Plan, src *semanticPlan) error {
	if src == nil || src.Motion == nil {
		return nil
	}
	if err := validateSemanticClipMotion(src.Motion); err != nil {
		return fmt.Errorf("overlay: motion: %w", err)
	}
	sourceIndex := -1
	for i := range plan.Layers {
		if plan.Layers[i].ID == "source" {
			sourceIndex = i
			break
		}
	}
	if sourceIndex < 0 {
		return fmt.Errorf("overlay: motion requires a source clip")
	}
	resolved, active := resolvePlanClipMotion(src.Motion, src.FPSNum, src.FPSDen, plan.Canvas.DurationFrames)
	if !active {
		return nil
	}
	baseX, baseY := 0.0, 0.0
	if len(plan.Layers[sourceIndex].Position) >= 2 {
		baseX = -plan.Layers[sourceIndex].Position[0]
		baseY = -plan.Layers[sourceIndex].Position[1]
	}
	// The travel extent is measured once on the source card (including its
	// frame padding, shadow and stroke) so every following layer moves the
	// exact same distance regardless of its own box size.
	travelX, travelY := clipMotionTravelExtent(plan.Layers[sourceIndex], src.Width, src.Height, src.ForegroundScale)
	var err error
	sourceIndex, err = lowerSourceFrameToAnimatedLayer(plan, sourceIndex)
	if err != nil {
		return fmt.Errorf("overlay: motion: %w", err)
	}
	foregroundGrid := src.ClipGrid != nil && src.ClipGrid.Scope == "foreground"
	for i := range plan.Layers {
		id := plan.Layers[i].ID
		isSource := id == "source"
		isGrid := id == "clip__grid"
		if !isSource && id != "source__frame" && id != "source__stroke" && !isGrid {
			continue
		}
		if isGrid && !foregroundGrid {
			continue
		}
		layer := &plan.Layers[i]
		animation, err := compileClipMotionAnimation(*layer, resolved, travelX, travelY)
		if err != nil {
			return fmt.Errorf("overlay: motion: %w", err)
		}
		var attach *LayerAnimation
		if isSource {
			attach = shiftAnimationPosition(animation, baseX, baseY)
		} else {
			attach = cloneLayerAnimation(animation)
		}
		if err := attachLayerAnimation(layer, attach); err != nil {
			return fmt.Errorf("overlay: motion: %w", err)
		}
		ensureMotionBlurEffect(layer, animation)
	}
	if err := addBlurFadeUnderstudies(plan, sourceIndex, resolved); err != nil {
		return fmt.Errorf("overlay: motion: %w", err)
	}
	return nil
}

// clipMotionBlurUnderstudyWindow is one short window where a blurred copy of
// the source video sits under the sharp card.
//
// Chronon's compiled (typed) lane lowers the `blur` track to an unknown
// property and keeps GaussianBlur static, so an animated blur radius never
// reaches the filter. The blur-fade is therefore a cross-dissolve: a static
// blurred copy of the video is visible only during the entrance/exit frames,
// the sharp card (same opacity fade) draws over it and hides it at hold. The
// copy ends at hold so the rest of the clip decodes the source once.
type clipMotionBlurUnderstudyWindow struct {
	id    string
	start int64
	end   int64
}

// clipMotionSampleTrack linearly samples an already baked (linear easing)
// track at a global timeline frame.
func clipMotionSampleTrack(track AnimationTrack, frame int64) (float64, bool) {
	if len(track.Keyframes) == 0 {
		return 0, false
	}
	first, ok := track.Keyframes[0].Value.(float64)
	if !ok {
		return 0, false
	}
	if frame <= track.Keyframes[0].Frame {
		return first, true
	}
	last := track.Keyframes[len(track.Keyframes)-1]
	lastValue, ok := last.Value.(float64)
	if !ok {
		return 0, false
	}
	if frame >= last.Frame {
		return lastValue, true
	}
	for i := 1; i < len(track.Keyframes); i++ {
		prev := track.Keyframes[i-1]
		cur := track.Keyframes[i]
		if frame > cur.Frame {
			continue
		}
		a, okA := prev.Value.(float64)
		b, okB := cur.Value.(float64)
		if !okA || !okB {
			return 0, false
		}
		span := cur.Frame - prev.Frame
		if span <= 0 {
			return b, true
		}
		t := float64(frame-prev.Frame) / float64(span)
		return a + (b-a)*t, true
	}
	return lastValue, true
}

func addBlurFadeUnderstudies(plan *Plan, sourceIndex int, resolved resolvedPlanClipMotion) error {
	if sourceIndex < 0 || sourceIndex >= len(plan.Layers) {
		return nil
	}
	source := plan.Layers[sourceIndex]
	if source.Type != "video" {
		return nil
	}
	var windows []clipMotionBlurUnderstudyWindow
	// The blurred copy is only needed while the phase is mid-flight: the
	// settled endpoint frame (entrance end / exit start) already shows the
	// sharp card at full opacity and must stay clean of blur halo.
	if resolved.entrance.active && resolved.entrance.blurs() {
		end := resolved.entrance.durationFrames - 1
		if end > resolved.lastFrame {
			end = resolved.lastFrame
		}
		if end >= 0 {
			windows = append(windows, clipMotionBlurUnderstudyWindow{
				id: "source__blur_in", start: 0, end: end,
			})
		}
	}
	if resolved.exit.active && resolved.exit.blurs() {
		start := resolved.exitStart + 1
		if start < 0 {
			start = 0
		}
		windows = append(windows, clipMotionBlurUnderstudyWindow{
			id: "source__blur_out", start: start, end: resolved.lastFrame,
		})
	}
	if len(windows) == 0 {
		return nil
	}
	if source.Animation == nil || len(source.Animation.Tracks) == 0 {
		return fmt.Errorf("blur_fade requires source animation tracks")
	}
	understudies := make([]Layer, 0, len(windows))
	for _, w := range windows {
		if w.end < w.start {
			continue
		}
		clone := source
		clone.ID = w.id
		clone.StartFrame = w.start
		clone.DurationFrames = w.end - w.start + 1
		clone.Masks = nil
		tracks := make([]AnimationTrack, 0, len(source.Animation.Tracks))
		for _, track := range source.Animation.Tracks {
			switch track.Property {
			case "position_x", "position_y", "opacity", "scale_x", "scale_y":
			default:
				continue
			}
			keys := make([]AnimationKeyframe, 0, w.end-w.start+1)
			for frame := w.start; frame <= w.end; frame++ {
				value, ok := clipMotionSampleTrack(track, frame)
				if !ok {
					continue
				}
				keys = append(keys, AnimationKeyframe{Frame: frame - w.start, Value: value})
			}
			if len(keys) == 0 {
				continue
			}
			tracks = append(tracks, AnimationTrack{Property: track.Property, Easing: "linear", Keyframes: keys})
		}
		clone.Animation = &LayerAnimation{Tracks: tracks}
		effects := make([]LayerEffect, 0, len(source.Effects)+1)
		for _, effect := range source.Effects {
			if effect.Type == "gaussian_blur" {
				continue
			}
			effects = append(effects, effect)
		}
		effects = append(effects, LayerEffect{
			Type:   "gaussian_blur",
			Params: map[string]any{"radius": clipMotionBlurRadiusPX},
		})
		clone.Effects = effects
		understudies = append(understudies, clone)
	}
	if len(understudies) == 0 {
		return nil
	}
	layers := make([]Layer, 0, len(plan.Layers)+len(understudies))
	layers = append(layers, plan.Layers[:sourceIndex]...)
	layers = append(layers, understudies...)
	layers = append(layers, plan.Layers[sourceIndex:]...)
	plan.Layers = layers
	return nil
}
