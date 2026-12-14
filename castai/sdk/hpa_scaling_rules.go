package sdk

import "encoding/json"

func (rules WorkloadoptimizationV1HPAScalingRules) MarshalJSON() ([]byte, error) {
	type scalingRules WorkloadoptimizationV1HPAScalingRules

	return json.Marshal(struct {
		scalingRules
		Tolerance *string `json:"tolerance,omitempty"`
	}{
		scalingRules: scalingRules(rules),
		Tolerance:    rules.Tolerance,
	})
}
