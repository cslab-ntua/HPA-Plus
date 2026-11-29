package validation

import (
	"fmt"
	api "github.com/cslab-ntua/HPA-Plus/api/v1alpha1"
	"github.com/cslab-ntua/HPA-Plus/internal/workloaddemand"
)

func validateRequestDemand(spec api.HPAPlusSpec) error {
	if spec.PredictionFailurePolicy != "" && spec.PredictionFailurePolicy != api.PredictionFailureHoldCurrent && spec.PredictionFailurePolicy != api.PredictionFailureReactive {
		return fmt.Errorf("predictionFailurePolicy must be HoldCurrent or Reactive")
	}
	for _, model := range spec.Models {
		if !model.UsesDemandPath() {
			continue
		}
		// cpuOnly runs the same demand path without request counters, so it needs the same settings.
		field := "requestDemand"
		if model.CPUOnly {
			field = "cpuOnly"
		}
		if spec.SyncPeriod == nil || *spec.SyncPeriod != 30000 {
			return fmt.Errorf("model %q: %s requires an explicit 30000 millisecond syncPeriod", model.Name, field)
		}
		if model.PredictivePolicy == nil || model.PredictionMaxAge == nil {
			return fmt.Errorf("model %q: %s requires predictivePolicy and predictionMaxAge", model.Name, field)
		}
		if spec.PredictionFailurePolicy != api.PredictionFailureHoldCurrent {
			return fmt.Errorf("%s requires predictionFailurePolicy HoldCurrent", field)
		}
		if spec.IncludeHPA == nil || *spec.IncludeHPA || spec.EffectiveMode() == api.ModeAssist {
			return fmt.Errorf("%s requires explicit includeHPA false and control or observe mode", field)
		}
		if model.RequestDemand == nil {
			continue
		}
		if err := workloaddemand.ValidateConfig(*model.RequestDemand); err != nil {
			return fmt.Errorf("model %q: %w", model.Name, err)
		}
	}
	return nil
}
