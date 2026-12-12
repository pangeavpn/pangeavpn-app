package ui

import (
	"math"
	"testing"
)

// The rail's spring must glide to its target without overshooting, at any
// frame time, and be at rest when it gets there.
func TestGlideStepSettlesWithoutOvershoot(t *testing.T) {
	for _, dt := range []float64{1.0 / 120, 1.0 / 60, 1.0 / 20} {
		pos, vel := 0.0, 0.0
		for i := 0; i < 600; i++ {
			pos, vel = glideStep(pos, vel, 100, dt)
			if pos > 100.0001 {
				t.Fatalf("dt=%v overshot: %v", dt, pos)
			}
		}
		if math.Abs(pos-100) > 0.01 || math.Abs(vel) > 0.01 {
			t.Fatalf("dt=%v did not settle: pos=%v vel=%v", dt, pos, vel)
		}
	}
}

// A retarget in flight keeps its velocity: no jump in position.
func TestGlideStepIsContinuous(t *testing.T) {
	pos, vel := 0.0, 0.0
	for i := 0; i < 10; i++ {
		pos, vel = glideStep(pos, vel, 100, 1.0/60)
	}
	next, _ := glideStep(pos, vel, 40, 1.0/60)
	if math.Abs(next-pos) > math.Abs(vel)/60+1 {
		t.Fatalf("position jumped on retarget: %v -> %v", pos, next)
	}
}
