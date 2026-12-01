package observability

import (
	"math"
	"strings"
)

// price is micro-dollars per token: USD per million tokens numerically equals
// micro-dollars per token. Keeping the unit explicit avoids a hidden 1e6.
type price struct {
	match      string
	inputPerM  float64
	outputPerM float64
}

var prices = []price{
	{"gpt-4o-mini", 0.15, 0.60},
	{"gpt-4.1-mini", 0.40, 1.60},
	{"gpt-4.1", 2.00, 8.00},
	{"gpt-4o", 2.50, 10.00},
	{"o1-mini", 1.10, 4.40},
	{"o1", 15.00, 60.00},
	{"deepseek-reasoner", 0.55, 2.19},
	{"deepseek-chat", 0.27, 1.10},
	{"qwen-plus", 0.40, 1.20},
	{"qwen-turbo", 0.05, 0.20},
}

// EstimateCost returns micro-dollars and whether the model matched a reference
// price. Unknown models are deliberately unpriced instead of guessed: a made-up
// cost is worse than "未配置参考价" in a cost-control dashboard.
func EstimateCost(model string, prompt, completion int) (int64, bool) {
	name := strings.ToLower(strings.TrimSpace(model))
	for _, p := range prices {
		if !strings.Contains(name, p.match) {
			continue
		}
		value := float64(prompt)*p.inputPerM + float64(completion)*p.outputPerM
		return int64(math.Round(value)), true
	}
	return 0, false
}
