package domain

import (
	"strings"
	"testing"
)

func TestHasCaptureExposure(t *testing.T) {
	for _, f := range []string{"", "0", "-1", "NaN", "+Inf", "Inf", "f/2", "1e999"} {
		if HasCaptureExposure(f, "1/200") {
			t.Errorf("invalid aperture accepted: %q", f)
		}
	}
	for _, shutter := range []string{"", " ", "0", "0.0", "0/1", "1/0", "1/0.00", "-1/2", "1/-3", "1/2/3", "1/", "2s", "NaN", "Inf", "1e-3", "1/NaN", strings.Repeat("9", 320)} {
		if HasCaptureExposure("2.8", shutter) {
			t.Errorf("invalid exposure accepted: %q", shutter)
		}
	}
	for _, shutter := range []string{"1/200", " 1/1000\t", "1.5/2.0", "0.005", ".5", "30"} {
		if !HasCaptureExposure("2.8", shutter) {
			t.Errorf("valid exposure rejected: %q", shutter)
		}
	}
}
