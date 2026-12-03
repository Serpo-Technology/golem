package daemon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"

	"golem/internal/grammar"
	"golem/wire"
)

type imgTransform struct {
	dx, dy int
	scale  float64
	gain   float64
	noise  float64
	bgMode string // "white", "twotone", "gradient", "shadow"
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

func synthHash(x, y, seed int) float64 {
	n := uint32(x*73856093 ^ y*19349663 ^ seed*83492791)
	n ^= n >> 13
	n *= 1274126177
	n ^= n >> 16
	return (float64(n&0xffff)/32767.5 - 1.0)
}

func renderRealScenePNG(t *testing.T, drawObj func(nx, ny float64) (color.RGBA, bool), tr imgTransform, seed int) []byte {
	t.Helper()
	const w, h = 160, 160
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	scale := tr.scale
	if scale <= 0 {
		scale = 1.0
	}
	gain := tr.gain
	if gain <= 0 {
		gain = 1.0
	}

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var br, bg, bb float64
			switch tr.bgMode {
			case "twotone":
				if y < h*55/100 {
					br, bg, bb = 236, 234, 226 // light wall
				} else {
					br, bg, bb = 112, 82, 54 // dark wooden tabletop
				}
			case "gradient":
				g := (float64(x)/float64(w)*0.5 + float64(y)/float64(h)*0.5)
				br = 245 - g*68
				bg = 242 - g*64
				bb = 232 - g*58
			case "shadow":
				br, bg, bb = 238, 238, 236
				dx, dy := float64(x-(w/2+14+tr.dx)), float64(y-(h/2+18+tr.dy))
				if dx*dx/(48*48)+dy*dy/(24*24) <= 1.0 {
					br *= 0.84
					bg *= 0.84
					bb *= 0.84
				}
			default:
				br, bg, bb = 248, 248, 248
			}

			nx := (float64(x-(w/2+tr.dx)) / (float64(w) / 2 * scale))
			ny := (float64(y-(h/2+tr.dy)) / (float64(h) / 2 * scale))
			r, g, b := br, bg, bb
			if c, fg := drawObj(nx, ny); fg {
				r, g, b = float64(c.R)*gain, float64(c.G)*gain, float64(c.B)*gain
				// Subtle shading across the object so real lighting is modeled cleanly.
				shade := 1.0 - 0.14*(nx*0.5+ny*0.5)
				r, g, b = r*shade, g*shade, b*shade
			}
			if tr.noise > 0 {
				d := synthHash(x, y, seed) * tr.noise * 255.0
				r, g, b = r+d, g+d, b+d
			}
			img.SetRGBA(x, y, color.RGBA{clampByte(r), clampByte(g), clampByte(b), 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type benchVisualClass struct {
	name string
	draw func(nx, ny float64) (color.RGBA, bool)
}

func benchmarkVisualClasses() []benchVisualClass {
	red := color.RGBA{215, 34, 34, 255}
	darkRed := color.RGBA{165, 22, 22, 255}
	orange := color.RGBA{235, 132, 24, 255}
	yellow := color.RGBA{238, 222, 34, 255}
	green := color.RGBA{38, 172, 62, 255}
	darkGreen := color.RGBA{22, 125, 42, 255}
	brown := color.RGBA{132, 78, 36, 255}
	blue := color.RGBA{34, 96, 220, 255}
	white := color.RGBA{244, 244, 244, 255}
	purple := color.RGBA{138, 46, 185, 255}
	black := color.RGBA{28, 30, 34, 255}
	gray := color.RGBA{118, 122, 130, 255}
	cyan := color.RGBA{30, 188, 205, 255}
	pink := color.RGBA{240, 120, 178, 255}

	return []benchVisualClass{
		{
			name: "apple",
			draw: func(nx, ny float64) (color.RGBA, bool) {
				if nx*nx+ny*ny <= 0.42*0.42 {
					if nx < -0.1 && ny < -0.1 {
						return darkRed, true
					}
					return red, true
				}
				return color.RGBA{}, false
			},
		},
		{
			name: "pear",
			draw: func(nx, ny float64) (color.RGBA, bool) {
				rad := 0.24 + 0.14*(ny+0.55)
				if ny >= -0.58 && ny <= 0.56 && math.Abs(nx) <= rad {
					return orange, true
				}
				return color.RGBA{}, false
			},
		},
		{
			name: "banana",
			draw: func(nx, ny float64) (color.RGBA, bool) {
				if math.Abs(nx) <= 0.64 {
					cy := -0.28 + 0.55*nx*nx
					if math.Abs(ny-cy) <= 0.11 {
						return yellow, true
					}
				}
				return color.RGBA{}, false
			},
		},
		{
			name: "leaf",
			draw: func(nx, ny float64) (color.RGBA, bool) {
				if (nx*nx)/(0.26*0.26)+(ny*ny)/(0.56*0.56) <= 1.0 {
					if math.Abs(nx) < 0.04 {
						return darkGreen, true
					}
					return green, true
				}
				return color.RGBA{}, false
			},
		},
		{
			name: "book",
			draw: func(nx, ny float64) (color.RGBA, bool) {
				if math.Abs(nx) <= 0.38 && math.Abs(ny) <= 0.42 {
					if nx < -0.28 {
						return color.RGBA{95, 52, 22, 255}, true
					}
					return brown, true
				}
				return color.RGBA{}, false
			},
		},
		{
			name: "mug",
			draw: func(nx, ny float64) (color.RGBA, bool) {
				// Solid body left/center plus open ring handle on the right -> open fill.
				if nx >= -0.34 && nx <= 0.14 && math.Abs(ny) <= 0.34 {
					return blue, true
				}
				hx, hy := nx-0.24, ny
				hr := math.Hypot(hx, hy)
				if nx >= 0.12 && hr >= 0.14 && hr <= 0.24 {
					return blue, true
				}
				return color.RGBA{}, false
			},
		},
		{
			name: "stripedcup",
			draw: func(nx, ny float64) (color.RGBA, bool) {
				if math.Abs(nx) <= 0.34 && math.Abs(ny) <= 0.34 {
					band := int((ny + 0.34) * 14)
					if band%2 == 0 {
						return red, true
					}
					return white, true
				}
				return color.RGBA{}, false
			},
		},
		{
			name: "grapes",
			draw: func(nx, ny float64) (color.RGBA, bool) {
				centers := [][3]float64{
					{0, -0.35, 0.16}, {-0.18, -0.15, 0.16}, {0.18, -0.15, 0.16},
					{-0.22, 0.08, 0.15}, {0, 0.08, 0.15}, {0.22, 0.08, 0.15},
					{-0.10, 0.28, 0.14}, {0.10, 0.28, 0.14}, {0, 0.44, 0.12},
				}
				for _, c := range centers {
					dx, dy := nx-c[0], ny-c[1]
					if dx*dx+dy*dy <= c[2]*c[2] {
						return purple, true
					}
				}
				return color.RGBA{}, false
			},
		},
		{
			name: "camera",
			draw: func(nx, ny float64) (color.RGBA, bool) {
				if math.Abs(nx) <= 0.42 && math.Abs(ny) <= 0.28 {
					if nx*nx+ny*ny <= 0.13*0.13 {
						return gray, true
					}
					return black, true
				}
				return color.RGBA{}, false
			},
		},
		{
			name: "bee",
			draw: func(nx, ny float64) (color.RGBA, bool) {
				if (nx*nx)/(0.48*0.48)+(ny*ny)/(0.26*0.26) <= 1.0 {
					band := int((nx + 0.48) * 10)
					if band%2 == 0 {
						return yellow, true
					}
					return black, true
				}
				return color.RGBA{}, false
			},
		},
		{
			name: "bottle",
			draw: func(nx, ny float64) (color.RGBA, bool) {
				if ny >= -0.64 && ny <= -0.30 && math.Abs(nx) <= 0.09 {
					return cyan, true
				}
				if ny > -0.30 && ny <= 0.56 && math.Abs(nx) <= 0.20 {
					return cyan, true
				}
				return color.RGBA{}, false
			},
		},
		{
			name: "bowl",
			draw: func(nx, ny float64) (color.RGBA, bool) {
				if ny >= -0.05 && ny <= 0.34 && (nx*nx)/(0.56*0.56)+((ny+0.05)*(ny+0.05))/(0.39*0.39) <= 1.0 {
					return pink, true
				}
				return color.RGBA{}, false
			},
		},
	}
}

func synthBenchToneHarmonics(freqs, amps []float64, durSec, gain float64, decayRate, pulseHz, noiseAmp float64, sweepTo float64, seed int) []byte {
	const sr = 16000
	n := int(durSec * sr)
	samples := make([]float64, n)
	phase := 0.0
	for i := 0; i < n; i++ {
		t := float64(i) / float64(sr)
		env := gain
		if decayRate > 0 {
			env *= math.Exp(-decayRate * t)
		}
		if pulseHz > 0 {
			if math.Sin(2*math.Pi*pulseHz*t) < 0 {
				env *= 0.04
			}
		}
		if sweepTo < 0 {
			// rising envelope
			env *= 0.3 + 0.7*(t/durSec)
		}
		var sig float64
		if sweepTo > 0 && len(freqs) > 0 {
			f0 := freqs[0]
			f := f0 + (sweepTo-f0)*(t/durSec)
			phase += 2 * math.Pi * f / float64(sr)
			sig = math.Sin(phase)
		} else if sweepTo < 0 && len(freqs) > 0 {
			f0 := freqs[0]
			f := f0 + ((-sweepTo)-f0)*(t/durSec)
			phase += 2 * math.Pi * f / float64(sr)
			sig = math.Sin(phase)
		} else {
			for k, f := range freqs {
				a := 1.0
				if k < len(amps) {
					a = amps[k]
				}
				sig += a * math.Sin(2*math.Pi*f*t)
			}
		}
		val := env * sig
		if noiseAmp > 0 {
			val += noiseAmp * synthHash(i, seed, 99)
		}
		if val > 0.98 {
			val = 0.98
		} else if val < -0.98 {
			val = -0.98
		}
		samples[i] = val
	}
	return EncodeWAV16(samples, sr)
}

func synthBenchBurstWAV(durSec, freqHz, gain, lpMix, hpMix, noiseAmp float64, seed int) []byte {
	const sr = 16000
	n := int(durSec * sr)
	samples := make([]float64, n)
	prev := 0.0
	for i := 0; i < n; i++ {
		t := float64(i) / float64(sr)
		raw := synthHash(i, seed, 31)
		if freqHz > 0 {
			raw = 0.65*math.Sin(2*math.Pi*freqHz*t)*math.Exp(-14*t) + 0.35*raw*math.Exp(-18*t)
		} else {
			raw *= math.Exp(-10 * t)
		}
		if hpMix > 0 {
			hp := raw - prev
			prev = raw
			raw = hpMix*hp + (1-hpMix)*raw
		}
		if lpMix > 0 {
			lp := 0.6*prev + 0.4*raw
			prev = lp
			raw = lpMix*lp + (1-lpMix)*raw
		}
		val := gain*raw + noiseAmp*synthHash(i, seed, 77)
		if val > 0.98 {
			val = 0.98
		} else if val < -0.98 {
			val = -0.98
		}
		samples[i] = val
	}
	return EncodeWAV16(samples, sr)
}

type benchAudioClass struct {
	name  string
	synth func(gain, freqMult, durMult, noiseAmp float64, seed int) []byte
}

func benchmarkAudioClasses() []benchAudioClass {
	return []benchAudioClass{
		{
			name: "chime",
			synth: func(gain, fm, dm, na float64, seed int) []byte {
				return synthBenchToneHarmonics([]float64{1050 * fm, 2100 * fm, 3150 * fm}, []float64{0.6, 0.25, 0.15}, 0.50*dm, gain*0.45, 5.5, 0, na, 0, seed)
			},
		},
		{
			name: "hum",
			synth: func(gain, fm, dm, na float64, seed int) []byte {
				return synthBenchToneHarmonics([]float64{120 * fm, 240 * fm}, []float64{0.85, 0.15}, 0.60*dm, gain*0.42, 0, 0, na, 0, seed)
			},
		},
		{
			name: "flute",
			synth: func(gain, fm, dm, na float64, seed int) []byte {
				return synthBenchToneHarmonics([]float64{440 * fm, 880 * fm}, []float64{0.8, 0.2}, 0.55*dm, gain*0.40, 0, 0, na, 0, seed)
			},
		},
		{
			name: "clap",
			synth: func(gain, fm, dm, na float64, seed int) []byte {
				return synthBenchBurstWAV(0.14*dm, 0, gain*0.85, 0, 0.5, na, seed)
			},
		},
		{
			name: "knock",
			synth: func(gain, fm, dm, na float64, seed int) []byte {
				return synthBenchBurstWAV(0.16*dm, 240*fm, gain*0.85, 0.85, 0, na, seed)
			},
		},
		{
			name: "alarm",
			synth: func(gain, fm, dm, na float64, seed int) []byte {
				return synthBenchToneHarmonics([]float64{880 * fm, 1760 * fm}, []float64{0.75, 0.25}, 0.85*dm, gain*0.45, 0, 4.0, na, 0, seed)
			},
		},
		{
			name: "vowel",
			synth: func(gain, fm, dm, na float64, seed int) []byte {
				return synthBenchToneHarmonics([]float64{150 * fm, 730 * fm, 1150 * fm, 2400 * fm}, []float64{0.45, 0.35, 0.20, 0.12}, 0.55*dm, gain*0.45, 0, 0, na, 0, seed)
			},
		},
		{
			name: "hiss",
			synth: func(gain, fm, dm, na float64, seed int) []byte {
				const sr = 16000
				dur := 0.55 * dm
				n := int(dur * sr)
				samples := make([]float64, n)
				prev := 0.0
				for i := 0; i < n; i++ {
					x := synthHash(i, seed, 53)
					hp := x - prev
					prev = x
					samples[i] = math.Max(-0.98, math.Min(0.98, gain*0.38*hp+na*synthHash(i, seed, 91)))
				}
				return EncodeWAV16(samples, sr)
			},
		},
		{
			name: "siren",
			synth: func(gain, fm, dm, na float64, seed int) []byte {
				return synthBenchToneHarmonics([]float64{320 * fm}, nil, 0.70*dm, gain*0.45, 0, 0, na, -1180*fm, seed)
			},
		},
		{
			name: "whistle",
			synth: func(gain, fm, dm, na float64, seed int) []byte {
				return synthBenchToneHarmonics([]float64{1350 * fm}, nil, 0.60*dm, gain*0.45, 2.2, 0, na, 520*fm, seed)
			},
		},
	}
}

func TestRealWorldVisionAndHearingRecognitionBenchmark(t *testing.T) {
	d, _ := testDaemon(t)

	// 1. Train 12 visual categories (2 clean-ish exemplars per class).
	vClasses := benchmarkVisualClasses()
	for _, vc := range vClasses {
		ex1 := renderRealScenePNG(t, vc.draw, imgTransform{scale: 1.0, gain: 1.0, bgMode: "white"}, 1)
		d.handle(wire.Request{Cmd: "see", Media: ex1}, nil)
		if got := say(t, d, "this is "+grammar.Indefinite(vc.name)).Say; !strings.Contains(strings.ToLower(got), vc.name) {
			t.Fatalf("vision train 1 failed for %s: %q", vc.name, got)
		}

		ex2 := renderRealScenePNG(t, vc.draw, imgTransform{dx: 6, dy: -4, scale: 0.92, gain: 0.90, bgMode: "white"}, 2)
		d.handle(wire.Request{Cmd: "see", Media: ex2}, nil)
		if got := say(t, d, "this is "+grammar.Indefinite(vc.name)).Say; !strings.Contains(strings.ToLower(got), vc.name) {
			t.Fatalf("vision train 2 failed for %s: %q", vc.name, got)
		}
	}

	// 2. Evaluate 4 unseen perturbed test variants per visual class (48 queries).
	vVariants := []imgTransform{
		{bgMode: "twotone", scale: 0.95, gain: 1.0},
		{bgMode: "gradient", dx: -10, dy: 4, scale: 0.88, gain: 0.95},
		{bgMode: "white", dx: 4, dy: -4, scale: 0.95, gain: 0.78, noise: 0.05},
		{bgMode: "shadow", dx: 16, dy: 6, scale: 0.80, gain: 1.08},
	}
	vTotal, vTop1, vTop3 := 0, 0, 0
	var vMisses []string
	for _, vc := range vClasses {
		for vi, tr := range vVariants {
			vTotal++
			pngBytes := renderRealScenePNG(t, vc.draw, tr, 100+vi)
			s, ok := d.measure(pngBytes)
			if !ok {
				t.Fatalf("failed to decode test image %s[%d]", vc.name, vi)
			}
			top3 := d.recognizeVisualTopK(s, 0, 3)
			gotTop := "(none)"
			if len(top3) > 0 {
				gotTop = d.conceptName(top3[0].Frag.ID, top3[0].Frag.Content, "en")
				if strings.EqualFold(gotTop, vc.name) {
					vTop1++
				}
				for _, m := range top3 {
					if strings.EqualFold(d.conceptName(m.Frag.ID, m.Frag.Content, "en"), vc.name) {
						vTop3++
						break
					}
				}
			}
			if !strings.EqualFold(gotTop, vc.name) {
				vMisses = append(vMisses, vc.name+"/"+tr.bgMode+"->"+gotTop)
			}
		}
	}

	// Evaluate OOD visual rejection (2 uniform gray/teal blank frames that match no trained object).
	vOOD, vOODRej := 0, 0
	for i, bg := range []string{"white", "gradient"} {
		vOOD++
		blank := renderRealScenePNG(t, func(nx, ny float64) (color.RGBA, bool) { return color.RGBA{}, false }, imgTransform{bgMode: bg}, 900+i)
		s, ok := d.measure(blank)
		if !ok {
			t.Fatal("failed to decode blank OOD image")
		}
		if top := d.recognizeVisualTopK(s, 0, 1); len(top) == 0 {
			vOODRej++
		}
	}

	// 3. Train 10 acoustic categories (2 exemplars each).
	aClasses := benchmarkAudioClasses()
	for _, ac := range aClasses {
		ex1 := ac.synth(1.0, 1.0, 1.0, 0, 10)
		d.handle(wire.Request{Cmd: "hear", Media: ex1, Mime: "audio/wav"}, nil)
		if got := say(t, d, "that sound is "+grammar.Indefinite(ac.name)).Say; !strings.Contains(strings.ToLower(got), ac.name) {
			t.Fatalf("audio train 1 failed for %s: %q", ac.name, got)
		}

		ex2 := ac.synth(0.85, 0.96, 0.95, 0, 11)
		d.handle(wire.Request{Cmd: "hear", Media: ex2, Mime: "audio/wav"}, nil)
		if got := say(t, d, "that sound is "+grammar.Indefinite(ac.name)).Say; !strings.Contains(strings.ToLower(got), ac.name) {
			t.Fatalf("audio train 2 failed for %s: %q", ac.name, got)
		}
	}

	// 4. Evaluate 4 unseen perturbed audio variants per class (40 queries).
	type aPerturb struct {
		label string
		gain  float64
		fm    float64
		dm    float64
		na    float64
	}
	aVariants := []aPerturb{
		{"quiet", 0.25, 1.0, 1.0, 0},
		{"pitch", 0.95, 1.07, 1.0, 0},
		{"noisy", 1.0, 1.0, 1.0, 0.04},
		{"trim", 1.20, 0.98, 0.80, 0.015},
	}
	aTotal, aTop1, aTop3 := 0, 0, 0
	var aMisses []string
	for _, ac := range aClasses {
		for ai, ap := range aVariants {
			aTotal++
			wavBytes := ac.synth(ap.gain, ap.fm, ap.dm, ap.na, 200+ai)
			samples, sr, err := DecodeWAV(wavBytes)
			if err != nil {
				t.Fatalf("decode test audio %s[%s]: %v", ac.name, ap.label, err)
			}
			desc := ExtractAcousticDescriptors(samples, sr)
			top3 := d.recognizeAudioTopK(desc, 0, 3)
			gotTop := "(none)"
			if len(top3) > 0 {
				gotTop = d.conceptName(top3[0].Frag.ID, top3[0].Frag.Content, "en")
				if strings.EqualFold(gotTop, ac.name) {
					aTop1++
				}
				for _, m := range top3 {
					if strings.EqualFold(d.conceptName(m.Frag.ID, m.Frag.Content, "en"), ac.name) {
						aTop3++
						break
					}
				}
			}
			if !strings.EqualFold(gotTop, ac.name) {
				aMisses = append(aMisses, ac.name+"/"+ap.label+"->"+gotTop)
			}
		}
	}

	vTop1Pct := float64(vTop1) / float64(vTotal)
	vTop3Pct := float64(vTop3) / float64(vTotal)
	aTop1Pct := float64(aTop1) / float64(aTotal)
	aTop3Pct := float64(aTop3) / float64(aTotal)
	t.Logf("VISION BENCHMARK (%d queries, %d classes): Top-1=%.3f (%d/%d), Top-3=%.3f (%d/%d), BlankOODRej=%d/%d misses=%v",
		vTotal, len(vClasses), vTop1Pct, vTop1, vTotal, vTop3Pct, vTop3, vTotal, vOODRej, vOOD, vMisses)
	t.Logf("HEARING BENCHMARK (%d queries, %d classes): Top-1=%.3f (%d/%d), Top-3=%.3f (%d/%d), misses=%v",
		aTotal, len(aClasses), aTop1Pct, aTop1, aTotal, aTop3Pct, aTop3, aTotal, aMisses)

	if vTop1Pct < 0.85 || vTop3Pct < 0.95 {
		t.Fatalf("vision recognition below target: Top-1=%.3f Top-3=%.3f (want >=0.85 / >=0.95)", vTop1Pct, vTop3Pct)
	}
	if vOODRej != vOOD {
		t.Fatalf("blank OOD frames should not match trained objects: rejected %d/%d", vOODRej, vOOD)
	}
	if aTop1Pct < 0.85 || aTop3Pct < 0.95 {
		t.Fatalf("hearing recognition below target: Top-1=%.3f Top-3=%.3f (want >=0.85 / >=0.95)", aTop1Pct, aTop3Pct)
	}
}
