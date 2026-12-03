package daemon

import (
	"encoding/binary"
	"errors"
	"math"
	"math/cmplx"
	"sort"
)

// Deterministic classical DSP acoustic descriptors computed directly inside
// the Go engine over raw PCM WAV audio, with zero external neural models or
// captioners. Extracted descriptors attach directly to perceived moments as
// interpretable KindFeature graph nodes (RelFeature) tagged EpistemicObserved.

// AcousticDescriptors holds interpretable physical measurements of one audio clip.
type AcousticDescriptors struct {
	SampleRate         int
	DurationSec        float64
	RMS                float64
	Peak               float64
	CrestFactor        float64
	ZCR                float64
	PitchHz            float64
	Harmonicity        float64
	SpectralCentroidHz float64
	OnsetRate          float64
	Bands              [8]float64 // normalized energy across 8 frequency bands
	LoudnessBand       string     // "silent", "quiet", "moderate", "loud"
	PitchBand          string     // "low", "mid", "high"
	TimbreBand         string     // "dark", "warm", "bright"
	QualityBand        string     // "tonal", "mixed", "noisy"
	EnvelopeBand       string     // "steady", "percussive", "pulsing", "rising", "falling"
}

var audioBandNames = [8]string{"sub", "bass", "lowmid", "mid", "uppermid", "presence", "brilliance", "air"}
var audioBandEdges = [9]float64{20, 80, 200, 500, 1200, 2500, 5000, 9000, 20000}

const (
	maxAudioDecodeSec   = 30
	audioBandFeatureMin = 0.14
)

// DecodeWAV decodes a standard PCM (8/16/24/32-bit) or 32-bit IEEE float WAV
// byte slice into mono normalized float64 samples in [-1, 1].
func DecodeWAV(data []byte) ([]float64, int, error) {
	if len(data) < 44 {
		return nil, 0, errors.New("wav too short")
	}
	if string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, 0, errors.New("not a RIFF/WAVE file")
	}
	var (
		audioFormat   uint16
		numChannels   uint16
		sampleRate    uint32
		bitsPerSample uint16
		gotFmt        bool
		pcmData       []byte
	)
	off := 12
	for off+8 <= len(data) {
		chunkID := string(data[off : off+4])
		chunkSize := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		off += 8
		if chunkSize < 0 || off+chunkSize > len(data) {
			if chunkID == "data" && off < len(data) {
				pcmData = data[off:]
				break
			}
			return nil, 0, errors.New("truncated wav chunk")
		}
		payload := data[off : off+chunkSize]
		switch chunkID {
		case "fmt ":
			if len(payload) < 16 {
				return nil, 0, errors.New("invalid wav fmt chunk")
			}
			audioFormat = binary.LittleEndian.Uint16(payload[0:2])
			numChannels = binary.LittleEndian.Uint16(payload[2:4])
			sampleRate = binary.LittleEndian.Uint32(payload[4:8])
			bitsPerSample = binary.LittleEndian.Uint16(payload[14:16])
			gotFmt = true
		case "data":
			pcmData = payload
		}
		off += chunkSize
		if chunkSize%2 == 1 && off < len(data) {
			off++ // RIFF word alignment pad byte
		}
	}
	if !gotFmt || len(pcmData) == 0 || numChannels == 0 || sampleRate == 0 {
		return nil, 0, errors.New("incomplete wav metadata or empty audio")
	}
	bytesPerSample := int(bitsPerSample) / 8
	if bytesPerSample == 0 {
		return nil, 0, errors.New("unsupported wav bit depth")
	}
	frameBytes := bytesPerSample * int(numChannels)
	totalFrames := len(pcmData) / frameBytes
	if totalFrames == 0 {
		return nil, 0, errors.New("empty wav frames")
	}
	maxFrames := int(sampleRate) * maxAudioDecodeSec
	if totalFrames > maxFrames {
		totalFrames = maxFrames
	}
	samples := make([]float64, totalFrames)
	for i := 0; i < totalFrames; i++ {
		var sum float64
		base := i * frameBytes
		for ch := 0; ch < int(numChannels); ch++ {
			pos := base + ch*bytesPerSample
			var v float64
			switch {
			case audioFormat == 1 && bitsPerSample == 8:
				v = (float64(pcmData[pos]) - 128.0) / 128.0
			case audioFormat == 1 && bitsPerSample == 16:
				v = float64(int16(binary.LittleEndian.Uint16(pcmData[pos:pos+2]))) / 32768.0
			case audioFormat == 1 && bitsPerSample == 24:
				raw := int32(pcmData[pos]) | int32(pcmData[pos+1])<<8 | int32(pcmData[pos+2])<<16
				if raw&0x800000 != 0 {
					raw |= ^0xffffff
				}
				v = float64(raw) / 8388608.0
			case audioFormat == 1 && bitsPerSample == 32:
				v = float64(int32(binary.LittleEndian.Uint32(pcmData[pos:pos+4]))) / 2147483648.0
			case audioFormat == 3 && bitsPerSample == 32:
				v = float64(math.Float32frombits(binary.LittleEndian.Uint32(pcmData[pos : pos+4])))
			default:
				return nil, 0, errors.New("unsupported wav encoding")
			}
			sum += v
		}
		samples[i] = sum / float64(numChannels)
	}
	return samples, int(sampleRate), nil
}

// EncodeWAV16 encodes mono float64 samples in [-1, 1] as 16-bit PCM WAV bytes.
func EncodeWAV16(samples []float64, sampleRate int) []byte {
	dataLen := len(samples) * 2
	out := make([]byte, 44+dataLen)
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(36+dataLen))
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:24], 1) // mono
	binary.LittleEndian.PutUint32(out[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(out[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(out[32:34], 2)
	binary.LittleEndian.PutUint16(out[34:36], 16)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], uint32(dataLen))
	for i, s := range samples {
		if s > 1 {
			s = 1
		} else if s < -1 {
			s = -1
		}
		v := int16(math.Round(s * 32767.0))
		binary.LittleEndian.PutUint16(out[44+i*2:44+i*2+2], uint16(v))
	}
	return out
}

// ExtractAcousticDescriptors computes loudness, pitch, harmonicity, spectral
// centroid, 8-band spectrum, onset rate, and temporal envelope from mono PCM.
func ExtractAcousticDescriptors(samples []float64, sampleRate int) AcousticDescriptors {
	var d AcousticDescriptors
	d.SampleRate = sampleRate
	if len(samples) == 0 || sampleRate <= 0 {
		d.LoudnessBand = "silent"
		d.EnvelopeBand = "silent"
		return d
	}
	d.DurationSec = float64(len(samples)) / float64(sampleRate)

	// 1. Overall RMS, peak, crest factor, and zero-crossing rate.
	var sumSq, peak float64
	crossings := 0
	for i, s := range samples {
		sumSq += s * s
		if a := math.Abs(s); a > peak {
			peak = a
		}
		if i > 0 && ((samples[i-1] >= 0 && s < 0) || (samples[i-1] < 0 && s >= 0)) {
			crossings++
		}
	}
	d.RMS = math.Sqrt(sumSq / float64(len(samples)))
	d.Peak = peak
	d.CrestFactor = peak / (d.RMS + 1e-9)
	d.ZCR = float64(crossings) / float64(len(samples))

	switch {
	case d.RMS < 0.008 && d.Peak < 0.03:
		d.LoudnessBand = "silent"
		d.EnvelopeBand = "silent"
		return d
	case d.RMS < 0.04:
		d.LoudnessBand = "quiet"
	case d.RMS < 0.18:
		d.LoudnessBand = "moderate"
	default:
		d.LoudnessBand = "loud"
	}

	// 2. Select the most energetic analysis window for pitch and FFT spectrum.
	winLen := 2048
	if len(samples) < winLen {
		winLen = prevPow2(len(samples))
	}
	if winLen < 128 {
		winLen = prevPow2(len(samples))
	}
	start := maxEnergyWindowStart(samples, winLen)
	win := samples[start : start+winLen]

	// 3. Autocorrelation pitch and harmonicity over 60 Hz .. 1600 Hz.
	minLag := sampleRate / 1600
	if minLag < 4 {
		minLag = 4
	}
	maxLag := sampleRate / 60
	if maxLag > winLen/2 {
		maxLag = winLen / 2
	}
	var energy0 float64
	for _, x := range win {
		energy0 += x * x
	}
	if energy0 > 1e-9 && maxLag > minLag {
		bestCorr := 0.0
		bestLag := 0
		for lag := minLag; lag <= maxLag; lag++ {
			var acc, eA, eB float64
			n := winLen - lag
			for i := 0; i < n; i++ {
				a, b := win[i], win[i+lag]
				acc += a * b
				eA += a * a
				eB += b * b
			}
			denom := math.Sqrt(eA * eB)
			if denom <= 1e-12 {
				continue
			}
			corr := acc / denom
			if corr > bestCorr {
				bestCorr = corr
				bestLag = lag
			}
		}
		d.Harmonicity = bestCorr
		if bestLag > 0 && bestCorr >= 0.25 {
			d.PitchHz = float64(sampleRate) / float64(bestLag)
		}
	}

	switch {
	case d.Harmonicity >= 0.55:
		d.QualityBand = "tonal"
	case d.Harmonicity >= 0.28:
		d.QualityBand = "mixed"
	default:
		d.QualityBand = "noisy"
	}

	// 4. Hann-windowed radix-2 FFT for spectral centroid and 8-band energy.
	if winLen >= 32 && (winLen&(winLen-1)) == 0 {
		buf := make([]complex128, winLen)
		for i := 0; i < winLen; i++ {
			w := 0.5 * (1.0 - math.Cos(2*math.Pi*float64(i)/float64(winLen-1)))
			buf[i] = complex(win[i]*w, 0)
		}
		fftInPlace(buf)
		half := winLen / 2
		var magSum, freqWeighted, totalPow float64
		for k := 1; k < half; k++ {
			freq := float64(k) * float64(sampleRate) / float64(winLen)
			mag := cmplx.Abs(buf[k])
			pow := mag * mag
			magSum += mag
			freqWeighted += freq * mag
			totalPow += pow
			for b := 0; b < 8; b++ {
				if freq >= audioBandEdges[b] && freq < audioBandEdges[b+1] {
					d.Bands[b] += pow
					break
				}
			}
		}
		if magSum > 1e-12 {
			d.SpectralCentroidHz = freqWeighted / magSum
		}
		if totalPow > 1e-12 {
			for b := 0; b < 8; b++ {
				d.Bands[b] /= totalPow
			}
		}
	}

	switch {
	case d.SpectralCentroidHz < 700:
		d.TimbreBand = "dark"
	case d.SpectralCentroidHz < 2200:
		d.TimbreBand = "warm"
	default:
		d.TimbreBand = "bright"
	}

	pitchRef := d.PitchHz
	if pitchRef <= 0 {
		pitchRef = d.SpectralCentroidHz
	}
	switch {
	case pitchRef < 240:
		d.PitchBand = "low"
	case pitchRef < 700:
		d.PitchBand = "mid"
	default:
		d.PitchBand = "high"
	}

	// 5. Short-time RMS envelope (25ms frames) for onset rate and temporal shape.
	frameSize := sampleRate / 40
	if frameSize < 64 {
		frameSize = 64
	}
	nFrames := len(samples) / frameSize
	if nFrames < 2 {
		if d.CrestFactor >= 4.2 || d.DurationSec < 0.25 {
			d.EnvelopeBand = "percussive"
		} else {
			d.EnvelopeBand = "steady"
		}
		return d
	}
	env := make([]float64, nFrames)
	onsets := 0
	for f := 0; f < nFrames; f++ {
		var ssq float64
		base := f * frameSize
		for i := 0; i < frameSize; i++ {
			x := samples[base+i]
			ssq += x * x
		}
		env[f] = math.Sqrt(ssq / float64(frameSize))
		if f > 0 && env[f] > 0.03 && env[f] > 2.2*math.Max(env[f-1], 0.005) {
			onsets++
		}
	}
	if d.DurationSec > 0 {
		d.OnsetRate = float64(onsets) / d.DurationSec
	}
	third := nFrames / 3
	if third < 1 {
		third = 1
	}
	var earlySum, lateSum float64
	for i := 0; i < third; i++ {
		earlySum += env[i]
		lateSum += env[nFrames-1-i]
	}
	earlyAvg := earlySum / float64(third)
	lateAvg := lateSum / float64(third)

	switch {
	case d.OnsetRate >= 2.5:
		d.EnvelopeBand = "pulsing"
	case d.CrestFactor >= 4.5 && (onsets <= 2 || d.DurationSec < 0.6):
		d.EnvelopeBand = "percussive"
	case lateAvg > 1.6*math.Max(earlyAvg, 0.005):
		d.EnvelopeBand = "rising"
	case earlyAvg > 1.6*math.Max(lateAvg, 0.005):
		d.EnvelopeBand = "falling"
	default:
		d.EnvelopeBand = "steady"
	}
	return d
}

// featureWeights maps acoustic descriptors to interpretable KindFeature names.
func (d AcousticDescriptors) featureWeights() map[string]float64 {
	feats := map[string]float64{}
	if d.LoudnessBand != "" {
		feats["aud:loudness:"+d.LoudnessBand] = 0.85
	}
	if d.PitchBand != "" {
		feats["aud:pitch:"+d.PitchBand] = 0.85
	}
	if d.TimbreBand != "" {
		feats["aud:timbre:"+d.TimbreBand] = 0.8
	}
	if d.QualityBand != "" {
		feats["aud:quality:"+d.QualityBand] = 0.85
	}
	if d.EnvelopeBand != "" {
		feats["aud:envelope:"+d.EnvelopeBand] = 0.8
	}
	if d.ZCR > 0 {
		switch {
		case d.ZCR < 0.04:
			feats["aud:zcr:low"] = 0.8
		case d.ZCR < 0.14:
			feats["aud:zcr:mid"] = 0.8
		default:
			feats["aud:zcr:high"] = 0.8
		}
	}
	if d.CrestFactor >= 4.5 {
		feats["aud:crest:sharp"] = 0.8
	} else if d.CrestFactor > 0 && d.CrestFactor < 2.5 {
		feats["aud:crest:smooth"] = 0.75
	}
	switch {
	case d.Harmonicity >= 0.80:
		feats["aud:harm:pure"] = 0.85
	case d.Harmonicity >= 0.45:
		feats["aud:harm:rich"] = 0.8
	case d.Harmonicity > 0 && d.Harmonicity < 0.28:
		feats["aud:harm:noisy"] = 0.8
	}
	if d.DurationSec > 0 {
		if d.DurationSec < 0.30 {
			feats["aud:dur:brief"] = 0.7
		} else if d.DurationSec >= 1.20 {
			feats["aud:dur:long"] = 0.7
		}
	}
	for i, name := range audioBandNames {
		if w := d.Bands[i]; w >= audioBandFeatureMin {
			feats["aud:band:"+name] = w
		}
	}
	return feats
}

func (d AcousticDescriptors) featureList() []string {
	fw := d.featureWeights()
	names := make([]string, 0, len(fw))
	for k := range fw {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

func prevPow2(n int) int {
	p := 1
	for p*2 <= n {
		p *= 2
	}
	return p
}

func maxEnergyWindowStart(samples []float64, winLen int) int {
	if len(samples) <= winLen {
		return 0
	}
	step := winLen / 4
	if step < 1 {
		step = 1
	}
	bestStart := 0
	bestEnergy := -1.0
	for start := 0; start+winLen <= len(samples); start += step {
		var e float64
		for i := 0; i < winLen; i++ {
			x := samples[start+i]
			e += x * x
		}
		if e > bestEnergy {
			bestEnergy = e
			bestStart = start
		}
	}
	return bestStart
}

// fftInPlace computes an in-place Cooley-Tukey radix-2 FFT. len(a) must be a power of 2.
func fftInPlace(a []complex128) {
	n := len(a)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			a[i], a[j] = a[j], a[i]
		}
	}
	for length := 2; length <= n; length <<= 1 {
		ang := -2 * math.Pi / float64(length)
		wlen := complex(math.Cos(ang), math.Sin(ang))
		for i := 0; i < n; i += length {
			w := complex(1, 0)
			half := length >> 1
			for j := 0; j < half; j++ {
				u := a[i+j]
				v := a[i+j+half] * w
				a[i+j] = u + v
				a[i+j+half] = u - v
				w *= wlen
			}
		}
	}
}
