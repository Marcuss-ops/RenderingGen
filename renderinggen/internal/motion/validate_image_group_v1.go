package motion

import "fmt"

import "slices"

func validateImageGroupV1(d MotionDefinition) error {
	if d.Category != "image_group_v1" {
		if d.GroupRecipe != nil {
			return fmt.Errorf("motion %q: group_recipe is only valid in image_group_v1", d.ID)
		}
		return nil
	}
	if err := validateImageGroupMetadata(d); err != nil {
		return err
	}
	if err := d.GroupRecipe.Validate(); err != nil {
		return fmt.Errorf("motion %q: %w", d.ID, err)
	}
	if d.GroupRecipe.Has3DTracks() != *d.Requires3D || d.GroupRecipe.Has3DTracks() != *d.RequiresCamera {
		return fmt.Errorf("motion %q: group recipe 3D/camera metadata does not match member tracks", d.ID)
	}
	if err := validateImageGroupRequiredProperties(d); err != nil {
		return err
	}
	if err := validateImageGroupMemberTracks(d); err != nil {
		return err
	}
	return d.GroupRecipe.ValidateRestingPose()
}

func validateImageGroupMetadata(d MotionDefinition) error {
	if !imageGroupTargetsValid(d) || !imageGroupBaseMetadataValid(d) || !imageGroupDurationMetadataValid(d) {
		return fmt.Errorf("motion %q: image_group_v1 requires a render-safe group recipe, target and duration metadata", d.ID)
	}
	return nil
}

func imageGroupTargetsValid(d MotionDefinition) bool {
	if len(d.Targets) == 1 && d.Targets[0] == "image_group" {
		return true
	}
	return d.GroupRecipe != nil && d.GroupRecipe.ApplyToAllMembers && len(d.Targets) == 2 &&
		slices.Contains(d.Targets, "image_group") && slices.Contains(d.Targets, "image")
}

func imageGroupBaseMetadataValid(d MotionDefinition) bool {
	return d.GroupRecipe != nil && d.Unit == "group" && d.SupportedTemplate == "image_popup" &&
		d.RenderSafe != nil && *d.RenderSafe && d.Requires3D != nil && d.RequiresCamera != nil
}

func imageGroupDurationMetadataValid(d MotionDefinition) bool {
	return d.DurationBounds != nil && d.DurationBounds.MinimumFrames >= 1 &&
		d.DurationBounds.MaximumFrames >= d.DurationBounds.MinimumFrames && d.Enter > 0 &&
		int64(d.Enter) <= d.DurationBounds.MaximumFrames && d.Exit >= 0 &&
		int64(d.Exit) < d.DurationBounds.MinimumFrames && len(d.SupportedContent) == 1 &&
		d.SupportedContent[0] == "image"
}

func validateImageGroupRequiredProperties(d MotionDefinition) error {
	if !slices.Contains(d.RequiredProperties, "position_x") ||
		!slices.Contains(d.RequiredProperties, "position_y") ||
		!slices.Contains(d.RequiredProperties, "scale") ||
		!slices.Contains(d.RequiredProperties, "opacity") {
		return fmt.Errorf("motion %q: group required_properties must include position_x, position_y, scale and opacity", d.ID)
	}
	return nil
}

func validateImageGroupMemberTracks(d MotionDefinition) error {
	for _, track := range d.GroupRecipe.MemberTracks {
		for _, key := range track.Tracks {
			for _, frame := range key.Keyframes {
				if err := validateImageGroupKeyframe(d.ID, track.MemberIndex, key.Property, frame.Value); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateImageGroupKeyframe(id string, memberIndex int, property string, value any) error {
	number, ok := motionNumericValue(value)
	if !ok {
		return fmt.Errorf("motion %q: member %d track %q has a non-numeric keyframe", id, memberIndex, property)
	}
	if property == "scale" && (number < 0.5 || number > 1.05) {
		return fmt.Errorf("motion %q: member %d scale %g is outside certified safe bounds [0.5, 1.05]", id, memberIndex, number)
	}
	if property == "opacity" && (number < 0 || number > 1) {
		return fmt.Errorf("motion %q: member %d opacity %g is outside [0,1]", id, memberIndex, number)
	}
	return nil
}
