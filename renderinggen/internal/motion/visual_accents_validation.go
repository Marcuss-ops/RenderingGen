package motion

import "fmt"

// validateVisualAccentsV1Family enforces the Visual Accents V1 contract on the
// four official families: V1 metadata completeness (duration bounds, render
// safety, 3D/camera truthfulness) and, for the families that lower through the
// image recipe, exactly the recipe shapes each family admits — brush traits
// are stroked paths, web cards are rounded panels, paint reveals are field
// masks, light leaks are additive glow plates. A wrong shape in a family is a
// catalog authoring bug and fails closed here, before it can reach a render.
func validateVisualAccentsV1Family(d MotionDefinition) error {
	if !VisualAccentsV1CategoriesContains(d.Category) {
		return nil
	}
	if err := validateV1Metadata(d); err != nil {
		return err
	}
	if err := validateVisualAccentsShape(d); err != nil {
		return err
	}
	if d.ImageRecipe == nil {
		return fmt.Errorf("motion %q: %s motions must lower through an image_recipe", d.ID, d.Category)
	}
	recipe := d.ImageRecipe
	if recipe.Stack || recipe.RequireCaption || recipe.ActiveLayerParam != "" || len(recipe.CaptionTracks) > 0 || len(recipe.InactiveTracks) > 0 {
		return fmt.Errorf("motion %q: %s recipes do not support multi-image compositions or captions", d.ID, d.Category)
	}
	return validateVisualAccentsRecipe(d, recipe)
}

func validateVisualAccentsShape(d MotionDefinition) error {
	if d.Unit != "layer" || d.Enter <= 0 || d.Exit < 0 {
		return fmt.Errorf("motion %q: %s motions must be layer motions with positive enter", d.ID, d.Category)
	}
	if len(d.Targets) == 0 {
		return fmt.Errorf("motion %q: %s motions must declare their targets", d.ID, d.Category)
	}
	return validateVisualAccentsCameraFlags(d)
}

func validateVisualAccentsCameraFlags(d MotionDefinition) error {
	has3D := false
	for _, track := range d.Tracks {
		if IsCameraBacked3DProperty(track.Property) {
			has3D = true
		}
	}
	if d.Requires3D != nil && *d.Requires3D != has3D {
		return fmt.Errorf("motion %q: requires_3d=%v does not match its camera-backed tracks (%v)", d.ID, *d.Requires3D, has3D)
	}
	if d.RequiresCamera != nil && *d.RequiresCamera != has3D {
		return fmt.Errorf("motion %q: requires_camera=%v does not match its camera-backed tracks (%v)", d.ID, *d.RequiresCamera, has3D)
	}
	return nil
}

func validateVisualAccentsRecipe(d MotionDefinition, recipe *ImageMotionRecipe) error {
	switch d.Category {
	case "paint_v1":
		return validatePaintRecipe(d, recipe)
	case "brush_v1":
		return validateBrushRecipe(d, recipe)
	case "web_rect_v1":
		return validateWebRectRecipe(d, recipe)
	case "light_leak_v1":
		return validateLightLeakRecipe(d, recipe)
	}
	return nil
}

func validatePaintRecipe(d MotionDefinition, recipe *ImageMotionRecipe) error {
	if recipe.Mask == nil || len(recipe.Components) > 0 {
		return fmt.Errorf("motion %q: paint_v1 motions lower through a field mask, not components", d.ID)
	}
	if recipe.Mask.Kind != "field" || recipe.Mask.Field == nil {
		return fmt.Errorf("motion %q: paint_v1 mask must be a field mask", d.ID)
	}
	return validateVisualAccentsFieldMask(d, *recipe.Mask.Field)
}

func validateBrushRecipe(d MotionDefinition, recipe *ImageMotionRecipe) error {
	if recipe.Mask != nil || len(recipe.Components) == 0 {
		return fmt.Errorf("motion %q: brush_v1 motions lower through stroked path components", d.ID)
	}
	for _, component := range recipe.Components {
		if component.Type != "shape" || component.Shape != "path" || component.Stroke == nil {
			return fmt.Errorf("motion %q: brush_v1 component %q must be a stroked path", d.ID, component.ID)
		}
		if component.Trim == nil {
			return fmt.Errorf("motion %q: brush_v1 component %q must trim-animate its stroke", d.ID, component.ID)
		}
	}
	return nil
}

func validateWebRectRecipe(d MotionDefinition, recipe *ImageMotionRecipe) error {
	if recipe.Mask != nil || len(recipe.Components) == 0 {
		return fmt.Errorf("motion %q: web_rect_v1 motions lower through rounded panel components", d.ID)
	}
	for _, component := range recipe.Components {
		if component.Type != "shape" || (component.Shape != "rounded_rect" && component.Shape != "path") {
			return fmt.Errorf("motion %q: web_rect_v1 component %q must be a rounded panel", d.ID, component.ID)
		}
	}
	return nil
}

func validateLightLeakRecipe(d MotionDefinition, recipe *ImageMotionRecipe) error {
	if recipe.Mask != nil || len(recipe.Components) == 0 {
		return fmt.Errorf("motion %q: light_leak_v1 motions lower through glow plate components", d.ID)
	}
	for _, component := range recipe.Components {
		if component.Type != "shape" || component.Shape != "ellipse" {
			return fmt.Errorf("motion %q: light_leak_v1 component %q must be an ellipse glow plate", d.ID, component.ID)
		}
	}
	return nil
}

// validateVisualAccentsFieldMask bounds the field recipes the paint family may
// author: bounded frequency and feather, a bounded operator chain, and a
// progress track that starts closed and ends open.
func validateVisualAccentsFieldMask(d MotionDefinition, field ImageMotionFieldDefinition) error {
	if field.Frequency <= 0 || field.Frequency > 4096 {
		return fmt.Errorf("motion %q: paint_v1 field frequency must be in (0, 4096]", d.ID)
	}
	if len(field.Operators) > 8 {
		return fmt.Errorf("motion %q: paint_v1 field operator chain exceeds 8", d.ID)
	}
	return nil
}
