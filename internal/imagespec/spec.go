package imagespec

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

const (
	Model          = "gpt-image-2"
	Model25        = "gpt-image-2.5"
	DefaultSize    = "1024x1024"
	DefaultQuality = "medium"
	DefaultFormat  = "png"
	DefaultCount   = 1
	MaxCount       = 10
	MinDimension   = 256
	MaxDimension   = 4096
	DimensionStep  = 16
	MaxPixelCount  = MaxDimension * MaxDimension
	MaxTotalPixels = 50_000_000

	OfficialMinPixels = 655_360
	OfficialMaxPixels = 8_294_400
	OfficialMaxEdge   = 3_840
	OfficialMaxRatio  = 3.0
)

type Dimensions struct {
	Width  int
	Height int
}

type TargetSizeGroup struct {
	Name  string
	Sizes []string
}

var Models = []string{
	Model,
	Model25,
	"gpt-image-1.5",
	"gpt-image-1",
	"gpt-image-1-mini",
	"chatgpt-image-latest",
}

// Sizes are comparison SKUs used to select an existing price row and its
// multiplier. GPT Image 2 itself accepts arbitrary official-compatible sizes.
var Sizes = []string{
	"1024x1024",
	"1536x1024",
	"1024x1536",
}

// CommonTargetSizeGroups is the shared GPT Image 2 preset catalog exposed in
// the Relay documentation and admin UI. These are client-facing output sizes;
// arbitrary WIDTHxHEIGHT targets remain supported as well.
var CommonTargetSizeGroups = []TargetSizeGroup{
	{
		Name: "1K",
		Sizes: []string{
			"1024x1024", "1536x1024", "1024x1536", "1024x768", "768x1024",
			"1280x1024", "1024x1280", "1536x864", "864x1536", "2048x1024",
			"1024x2048", "1536x512", "512x1536", "2016x864", "864x2016",
		},
	},
	{
		Name: "2K",
		Sizes: []string{
			"2048x2048", "2048x1360", "1360x2048", "2048x1536", "1536x2048",
			"2560x2048", "2048x2560", "2048x1152", "1152x2048", "2688x1344",
			"1344x2688", "3072x1024", "1024x3072", "2688x1152", "1152x2688",
		},
	},
	{
		Name: "4K",
		Sizes: []string{
			"2880x2880", "3520x2336", "2336x3520", "3312x2480", "2480x3312",
			"3216x2576", "2576x3216", "3840x2160", "2160x3840", "3840x1920",
			"1920x3840", "3840x1280", "1280x3840", "3840x1648", "1648x3840",
		},
	},
}

var Qualities = []string{"low", "medium", "high"}
var Formats = []string{"png", "jpeg", "webp"}
var VariationSizes = []string{"256x256", "512x512", "1024x1024"}

func ValidSize(value string) bool          { return contains(Sizes, value) }
func UsesImage2Canvas(model string) bool   { return model == Model || model == Model25 }
func ValidModel(value string) bool         { return contains(Models, value) }
func ValidQuality(value string) bool       { return contains(Qualities, value) }
func ValidFormat(value string) bool        { return contains(Formats, value) }
func ValidVariationSize(value string) bool { return contains(VariationSizes, value) }

func ValidCount(value int) bool { return value >= 1 && value <= MaxCount }

func NormalizeTargetSize(value string) (string, Dimensions, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "auto") {
		value = DefaultSize
	}
	value = strings.ToLower(strings.ReplaceAll(value, "×", "x"))
	// Relay convenience aliases. Exact WIDTHxHEIGHT values remain available
	// when clients need a different aspect ratio or pixel count.
	switch value {
	case "1k", "1k-square":
		value = "1024x1024"
	case "2k", "2k-square":
		value = "2048x2048"
	case "2k-landscape":
		value = "2048x1152"
	case "2k-portrait":
		value = "1152x2048"
	case "4k", "4k-landscape":
		value = "3840x2160"
	case "4k-portrait":
		value = "2160x3840"
	}
	parts := strings.Split(value, "x")
	if len(parts) != 2 {
		return "", Dimensions{}, errors.New("图片尺寸必须使用 WIDTHxHEIGHT 格式")
	}
	width, widthErr := strconv.Atoi(strings.TrimSpace(parts[0]))
	height, heightErr := strconv.Atoi(strings.TrimSpace(parts[1]))
	if widthErr != nil || heightErr != nil || width < MinDimension || width > MaxDimension ||
		height < MinDimension || height > MaxDimension || width*height > MaxPixelCount {
		return "", Dimensions{}, errors.New("图片宽度和高度必须在 256–4096 px 之间")
	}
	if width%DimensionStep != 0 || height%DimensionStep != 0 {
		return "", Dimensions{}, errors.New("图片宽度和高度都必须是 16 px 的倍数")
	}
	dimensions := Dimensions{Width: width, Height: height}
	return dimensions.String(), dimensions, nil
}

func (d Dimensions) String() string {
	return strconv.Itoa(d.Width) + "x" + strconv.Itoa(d.Height)
}

func ValidTargetSize(value string) bool {
	_, _, err := NormalizeTargetSize(value)
	return err == nil
}

func ValidTargetCount(value string, count int) bool {
	if !ValidCount(count) {
		return false
	}
	_, dimensions, err := NormalizeTargetSize(value)
	if err != nil {
		return false
	}
	return int64(dimensions.Width)*int64(dimensions.Height)*int64(count) <= MaxTotalPixels
}

// PricedSize selects the closest supported upstream aspect ratio. Ties prefer
// the larger source canvas so post-processing has more detail to work with.
func PricedSize(target string) (string, error) {
	_, dimensions, err := NormalizeTargetSize(target)
	if err != nil {
		return "", err
	}
	targetRatio := float64(dimensions.Width) / float64(dimensions.Height)
	best := ""
	bestDistance := math.MaxFloat64
	bestPixels := 0
	for _, candidate := range Sizes {
		_, candidateDimensions, candidateErr := NormalizeTargetSize(candidate)
		if candidateErr != nil {
			continue
		}
		candidateRatio := float64(candidateDimensions.Width) / float64(candidateDimensions.Height)
		distance := math.Abs(math.Log(targetRatio / candidateRatio))
		pixels := candidateDimensions.Width * candidateDimensions.Height
		if distance < bestDistance-1e-9 || (math.Abs(distance-bestDistance) <= 1e-9 && pixels > bestPixels) {
			best = candidate
			bestDistance = distance
			bestPixels = pixels
		}
	}
	if best == "" {
		return "", errors.New("没有可用的上游图片尺寸")
	}
	return best, nil
}

// ValidOfficialSize reports whether a target can be sent directly to GPT Image
// 2 according to the published arbitrary-size constraints.
func ValidOfficialSize(target string) bool {
	_, dimensions, err := NormalizeTargetSize(target)
	if err != nil {
		return false
	}
	return validOfficialDimensions(dimensions)
}

func validOfficialDimensions(dimensions Dimensions) bool {
	if dimensions.Width%DimensionStep != 0 || dimensions.Height%DimensionStep != 0 ||
		dimensions.Width > OfficialMaxEdge || dimensions.Height > OfficialMaxEdge {
		return false
	}
	pixels := dimensions.Width * dimensions.Height
	if pixels < OfficialMinPixels || pixels > OfficialMaxPixels {
		return false
	}
	ratio := float64(dimensions.Width) / float64(dimensions.Height)
	return ratio >= 1/OfficialMaxRatio && ratio <= OfficialMaxRatio
}

// OfficialSize returns the exact target when GPT Image 2 accepts it. Otherwise
// it finds the closest legal upstream canvas, preserving aspect ratio first and
// pixel area second. Relay post-processing still returns the client's exact
// requested dimensions.
func OfficialSize(target string) (string, error) {
	_, targetDimensions, err := NormalizeTargetSize(target)
	if err != nil {
		return "", err
	}
	if validOfficialDimensions(targetDimensions) {
		return targetDimensions.String(), nil
	}
	targetRatio := float64(targetDimensions.Width) / float64(targetDimensions.Height)
	targetRatio = math.Max(1/OfficialMaxRatio, math.Min(OfficialMaxRatio, targetRatio))
	targetPixels := targetDimensions.Width * targetDimensions.Height
	targetPixels = max(OfficialMinPixels, min(OfficialMaxPixels, targetPixels))

	best := Dimensions{}
	bestScore := math.MaxFloat64
	bestAreaDistance := math.MaxFloat64
	for width := 16; width <= OfficialMaxEdge; width += 16 {
		for height := 16; height <= OfficialMaxEdge; height += 16 {
			candidate := Dimensions{Width: width, Height: height}
			if !validOfficialDimensions(candidate) {
				continue
			}
			ratio := float64(width) / float64(height)
			area := width * height
			ratioDistance := math.Abs(math.Log(ratio / targetRatio))
			areaDistance := math.Abs(math.Log(float64(area) / float64(targetPixels)))
			score := ratioDistance*100 + areaDistance
			if score < bestScore-1e-12 ||
				(math.Abs(score-bestScore) <= 1e-12 && areaDistance < bestAreaDistance-1e-12) ||
				(math.Abs(score-bestScore) <= 1e-12 && math.Abs(areaDistance-bestAreaDistance) <= 1e-12 && area > best.Width*best.Height) {
				best = candidate
				bestScore = score
				bestAreaDistance = areaDistance
			}
		}
	}
	if best.Width == 0 {
		return "", errors.New("没有可用的 GPT Image 2 上游画布")
	}
	return best.String(), nil
}

// OutputTokens implements OpenAI's public GPT Image 2 output-token calculator.
// The result is deterministic for the upstream canvas and quality.
func OutputTokens(size, quality string) (int64, error) {
	_, dimensions, err := NormalizeTargetSize(size)
	if err != nil || !validOfficialDimensions(dimensions) {
		return 0, errors.New("图片尺寸不符合 GPT Image 2 官方画布规则")
	}
	qualitySide := 0
	switch quality {
	case "low":
		qualitySide = 16
	case "medium":
		qualitySide = 48
	case "high":
		qualitySide = 96
	default:
		return 0, errors.New("图片质量只能是 low、medium 或 high")
	}
	longSide := max(dimensions.Width, dimensions.Height)
	shortSide := min(dimensions.Width, dimensions.Height)
	scaledShort := (qualitySide*shortSide + longSide/2) / longSide
	gridWidth, gridHeight := qualitySide, scaledShort
	if dimensions.Height > dimensions.Width {
		gridWidth, gridHeight = scaledShort, qualitySide
	}
	pixels := int64(dimensions.Width) * int64(dimensions.Height)
	numerator := int64(gridWidth) * int64(gridHeight) * (2_000_000 + pixels)
	const denominator int64 = 4_000_000
	return (numerator + denominator - 1) / denominator, nil
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
