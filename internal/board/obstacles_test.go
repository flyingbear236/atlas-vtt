package board

import (
	"testing"
)

func TestObstacleVisualPresetInheritance(t *testing.T) {
	p := &CompiledObstaclePresets{Values: map[string]ObstaclePreset{"glass": {Color: "#123456", VisionSide: 1, HideTokens: true}}}
	segment := ObstacleSegment{PresetID: "glass"}
	if color, side, hide := segment.Visual(p); color != "#123456" || side != 1 || !hide {
		t.Fatal("preset visuals not inherited")
	}
	color, side, hide := "", 0, false
	segment.Color, segment.VisionSide, segment.HideTokens = &color, &side, &hide
	if c, d, h := segment.Visual(p); c != "" || d != 0 || h {
		t.Fatal("explicit zero values must override preset")
	}
}
