package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"strings"
)

const blurHashAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz#$%*+,-.:;=?@[]^_{|}~"

func decodeBase83(s string) int {
	value := 0
	for i := range len(s) {
		digit := strings.IndexByte(blurHashAlphabet, s[i])
		if digit < 0 {
			return -1
		}
		value = value*83 + digit
	}
	return value
}

// A sender can supply a small preview in the attachment metadata as a BlurHash.
// https://github.com/woltapp/blurhash/blob/master/Algorithm.md
func blurHashPoster(hash string, sourceWidth, sourceHeight uint32) []byte {
	if len(hash) < 6 {
		return nil
	}
	size, magnitude, average := decodeBase83(hash[:1]), decodeBase83(hash[1:2]), decodeBase83(hash[2:6])
	if size < 0 || size > 80 || magnitude < 0 || average < 0 || average > 0xffffff {
		return nil
	}
	nx, ny := size%9+1, size/9+1
	total := nx * ny
	if len(hash) != 4+2*total {
		return nil
	}
	coefficients := make([][3]float64, total)
	for i := range 3 {
		srgb := float64((average>>((2-i)*8))&255) / 255
		coefficients[0][i] = srgbToLinear(srgb)
	}
	for i := 1; i < total; i++ {
		raw := decodeBase83(hash[4+2*i : 6+2*i])
		if raw < 0 || raw >= 19*19*19 {
			return nil
		}
		channels := [3]int{raw / (19 * 19), raw / 19 % 19, raw % 19}
		for channel, sample := range channels {
			adjusted := float64(sample-9) / 9
			coefficients[i][channel] = math.Copysign(adjusted*adjusted, adjusted) * float64(magnitude+1) / 166
		}
	}
	width, height := 48, 36
	if sourceWidth > 0 && sourceHeight > 0 {
		factor := 48 / float64(max(sourceWidth, sourceHeight))
		width = max(1, int(float64(sourceWidth)*factor))
		height = max(1, int(float64(sourceHeight)*factor))
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			var linear [3]float64
			for i, component := range coefficients {
				basis := math.Cos(math.Pi*float64(i%nx*x)/float64(width)) *
					math.Cos(math.Pi*float64(i/nx*y)/float64(height))
				for c := range 3 {
					linear[c] += basis * component[c]
				}
			}
			img.SetRGBA(x, y, color.RGBA{
				R: linearToSRGB(linear[0]), G: linearToSRGB(linear[1]), B: linearToSRGB(linear[2]), A: 255,
			})
		}
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, img, nil) != nil {
		return nil
	}
	return out.Bytes()
}

func linearToSRGB(v float64) uint8 {
	v = max(0, min(1, v))
	if v <= 0.0031308 {
		return uint8(v*12.92*255 + 0.5)
	}
	return uint8((1.055*math.Pow(v, 1/2.4)-0.055)*255 + 0.5)
}

func encodeBase83(out *strings.Builder, value, digits int) {
	divisor := 1
	for range digits - 1 {
		divisor *= 83
	}
	for range digits {
		out.WriteByte(blurHashAlphabet[value/divisor%83])
		divisor /= 83
	}
}

func encodeBlurHash(frame image.Image) string {
	// Keep more detail in the preview shown while the recipient fetches the video.
	const nx, ny, sampleWidth, sampleHeight = 6, 6, 32, 32
	bounds := frame.Bounds()
	if bounds.Empty() {
		return ""
	}
	var horizontal [sampleWidth][nx]float64
	var vertical [sampleHeight][ny]float64
	for x := range sampleWidth {
		for component := range nx {
			horizontal[x][component] = math.Cos(math.Pi * float64(component*x) / sampleWidth)
		}
	}
	for y := range sampleHeight {
		for component := range ny {
			vertical[y][component] = math.Cos(math.Pi * float64(component*y) / sampleHeight)
		}
	}
	var coefficients [nx * ny][3]float64
	for y := range sampleHeight {
		for x := range sampleWidth {
			r, g, b, _ := frame.At(bounds.Min.X+x*bounds.Dx()/sampleWidth, bounds.Min.Y+y*bounds.Dy()/sampleHeight).RGBA()
			linear := [3]float64{srgbToLinear(float64(r) / 65535), srgbToLinear(float64(g) / 65535), srgbToLinear(float64(b) / 65535)}
			for i := range coefficients {
				basis := horizontal[x][i%nx] * vertical[y][i/nx] / (sampleWidth * sampleHeight)
				if i != 0 {
					basis *= 2
				}
				for channel := range linear {
					coefficients[i][channel] += linear[channel] * basis
				}
			}
		}
	}

	maximum := 0.0
	for _, coefficient := range coefficients[1:] {
		for _, channel := range coefficient {
			maximum = max(maximum, math.Abs(channel))
		}
	}
	magnitude := min(82, max(0, int(math.Floor(maximum*166-0.5))))
	scale := float64(magnitude+1) / 166
	average := int(linearToSRGB(coefficients[0][0]))<<16 |
		int(linearToSRGB(coefficients[0][1]))<<8 | int(linearToSRGB(coefficients[0][2]))
	var out strings.Builder
	encodeBase83(&out, (nx-1)+(ny-1)*9, 1)
	encodeBase83(&out, magnitude, 1)
	encodeBase83(&out, average, 4)
	for _, coefficient := range coefficients[1:] {
		value := 0
		for _, channel := range coefficient {
			signedRoot := math.Copysign(math.Sqrt(math.Abs(channel/scale)), channel)
			value = value*19 + max(0, min(18, int(math.Floor(signedRoot*9+9.5))))
		}
		encodeBase83(&out, value, 2)
	}
	return out.String()
}

func srgbToLinear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}
