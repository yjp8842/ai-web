package portal

import "slices"

// Fit is how well a model artifact fits a GPU.
type Fit string

const (
	FitOK      Fit = "ok"
	FitTight   Fit = "tight"
	FitNo      Fit = "no"
	FitUnknown Fit = "unknown"
)

// FitResult is the VRAM fit of one artifact on one spec.
type FitResult struct {
	Fit         Fit      `json:"fit"`
	RequiredGiB *float64 `json:"requiredGiB,omitempty"`
	GPUGiB      *float64 `json:"gpuGiB,omitempty"`
	Ratio       *float64 `json:"ratio,omitempty"`
	Reason      string   `json:"reason"`
}

// FitRule holds the margins added to the artifact download size.
type FitRule struct {
	VLLMMarginGiB   float64
	OllamaMarginGiB float64
}

// longContextWithoutLimit is the context length above which a vLLM artifact
// without --max-model-len is lowered one level: the KV cache for the default
// maximum length may not fit even when the weights do (etri.md, Ministral on L4).
const longContextWithoutLimit = 32768

// Judge computes the fit:  r = (size + margin) / (gpuMemoryGB × gpuCount).
// r ≤ 0.8 ok, ≤ 0.95 tight, otherwise no. Unknown when a size is missing.
func (r FitRule) Judge(sizeGiB *float64, runtimeID string, args []string, contextLength int, gpuMemGB float64, gpuCount int) FitResult {
	if gpuCount <= 0 || gpuMemGB <= 0 {
		return FitResult{Fit: FitUnknown, Reason: "GPU 메모리 정보가 없습니다"}
	}
	gpu := gpuMemGB * float64(gpuCount)
	if sizeGiB == nil {
		return FitResult{Fit: FitUnknown, GPUGiB: &gpu, Reason: "모델 크기를 알 수 없습니다"}
	}
	margin := r.VLLMMarginGiB
	if runtimeID == "ollama" {
		margin = r.OllamaMarginGiB
	}
	req := *sizeGiB + margin
	ratio := req / gpu
	res := FitResult{RequiredGiB: &req, GPUGiB: &gpu, Ratio: &ratio}
	switch {
	case ratio <= 0.8:
		res.Fit, res.Reason = FitOK, "GPU 메모리에 여유가 있습니다"
	case ratio <= 0.95:
		res.Fit, res.Reason = FitTight, "KV 캐시 여유가 적습니다. vLLM이면 --max-model-len을 줄이세요"
	default:
		res.Fit, res.Reason = FitNo, "모델이 GPU 메모리를 넘습니다"
	}
	if res.Fit == FitOK && runtimeID == "vllm" && contextLength > longContextWithoutLimit && !slices.Contains(args, "--max-model-len") {
		res.Fit, res.Reason = FitTight, "긴 기본 컨텍스트 길이로는 KV 캐시가 모자랄 수 있습니다. --max-model-len을 지정하세요"
	}
	return res
}
