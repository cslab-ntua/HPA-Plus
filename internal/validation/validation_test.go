package validation

import (
	"strings"
	"testing"

	hpaplusv1alpha1 "github.com/cslab-ntua/HPA-Plus/api/v1alpha1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
)

func int32Ptr(v int32) *int32 {
	return &v
}

func intPtr(v int) *int {
	return &v
}

func float64Ptr(v float64) *float64 {
	return &v
}

func makeCPUUtilizationMetric(target int32) autoscalingv2.MetricSpec {
	return autoscalingv2.MetricSpec{
		Type: autoscalingv2.ResourceMetricSourceType,
		Resource: &autoscalingv2.ResourceMetricSource{
			Name: corev1.ResourceCPU,
			Target: autoscalingv2.MetricTarget{
				Type:               autoscalingv2.UtilizationMetricType,
				AverageUtilization: int32Ptr(target),
			},
		},
	}
}

// withRequestDemand gives a test model the request demand every model needs, with the settings it requires.
func withRequestDemand(model hpaplusv1alpha1.Model) hpaplusv1alpha1.Model {
	if model.RequestDemand == nil {
		model.RequestDemand = &hpaplusv1alpha1.RequestDemandConfig{Traffic: hpaplusv1alpha1.TrafficProviderConfig{
			Provider: "prometheus", ArrivalsMetric: "started_total", CompletionsMetric: "finished_total",
			ArrivalSemantics: "started", CompletionSemantics: "finished", RetrySemantics: "attempts"}}
	}
	if model.PredictivePolicy == nil {
		model.PredictivePolicy = &hpaplusv1alpha1.PredictivePolicy{}
	}
	if model.PredictionMaxAge == nil {
		model.PredictionMaxAge = intPtr(120000)
	}
	return model
}

// demandSettings are the spec settings request demand requires.
func demandSettings(spec *hpaplusv1alpha1.HPAPlusSpec) {
	no, cadence := false, 30000
	spec.SyncPeriod, spec.IncludeHPA, spec.PredictionFailurePolicy = &cadence, &no, hpaplusv1alpha1.PredictionFailureHoldCurrent
}

func makeInstance(model hpaplusv1alpha1.Model) *hpaplusv1alpha1.HPAPlus {
	model = withRequestDemand(model)
	instance := &hpaplusv1alpha1.HPAPlus{
		Spec: hpaplusv1alpha1.HPAPlusSpec{
			ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{APIVersion: "apps/v1", Kind: "Deployment", Name: "app"},
			MaxReplicas:    10,
			Metrics:        []autoscalingv2.MetricSpec{makeCPUUtilizationMetric(70)},
			Models:         []hpaplusv1alpha1.Model{model},
		},
	}
	demandSettings(&instance.Spec)
	return instance
}

func makeInstanceWithoutMetrics(model hpaplusv1alpha1.Model) *hpaplusv1alpha1.HPAPlus {
	model = withRequestDemand(model)
	instance := &hpaplusv1alpha1.HPAPlus{
		Spec: hpaplusv1alpha1.HPAPlusSpec{
			MaxReplicas: 10,
			Models:      []hpaplusv1alpha1.Model{model},
		},
	}
	demandSettings(&instance.Spec)
	return instance
}

func TestValidateRejectsInvalidTreeModelParameters(t *testing.T) {
	tests := []struct {
		name    string
		model   hpaplusv1alpha1.Model
		wantErr string
	}{
		{
			name: "xgboost-zero-subsample",
			model: hpaplusv1alpha1.Model{
				Name: "xb",
				Type: hpaplusv1alpha1.TypeXGBoost,
				XGBoost: &hpaplusv1alpha1.XGBoost{
					HistorySize: 10,
					LookAhead:   1000,
					Lags:        4,
					Subsample:   float64Ptr(0),
				},
			},
			wantErr: "XGBoost subsample must be in (0, 1]",
		},
		{
			name: "xgboost-zero-colsample",
			model: hpaplusv1alpha1.Model{
				Name: "xb",
				Type: hpaplusv1alpha1.TypeXGBoost,
				XGBoost: &hpaplusv1alpha1.XGBoost{
					HistorySize:     10,
					LookAhead:       1000,
					Lags:            4,
					ColsampleBytree: float64Ptr(0),
				},
			},
			wantErr: "XGBoost colsampleBytree must be in (0, 1]",
		},
		{
			name:    "tirex-missing-config",
			model:   hpaplusv1alpha1.Model{Name: "tx", Type: hpaplusv1alpha1.TypeTiRex},
			wantErr: "no TiRex configuration provided",
		},
		{
			name: "tirex-history-too-long",
			model: hpaplusv1alpha1.Model{Name: "tx", Type: hpaplusv1alpha1.TypeTiRex,
				TiRex: &hpaplusv1alpha1.TiRex{HistorySize: 2049, LookAhead: 1000}},
			wantErr: "TiRex historySize must be between 2 and 2048",
		},
		{
			name: "tirex-quantile-between-levels",
			model: hpaplusv1alpha1.Model{Name: "tx", Type: hpaplusv1alpha1.TypeTiRex,
				TiRex: &hpaplusv1alpha1.TiRex{HistorySize: 20, LookAhead: 1000, QuantileLevel: float64Ptr(0.85)}},
			wantErr: "TiRex quantileLevel must be one of 0.1, 0.2, ..., 0.9",
		},
		{
			name:    "toto-missing-config",
			model:   hpaplusv1alpha1.Model{Name: "tt", Type: hpaplusv1alpha1.TypeToto},
			wantErr: "no Toto configuration provided",
		},
		{
			name: "toto-quantile-between-levels",
			model: hpaplusv1alpha1.Model{Name: "tt", Type: hpaplusv1alpha1.TypeToto,
				Toto: &hpaplusv1alpha1.Toto{HistorySize: 20, LookAhead: 1000, QuantileLevel: float64Ptr(0.85)}},
			wantErr: "Toto quantileLevel must be one of 0.1, 0.2, ..., 0.9",
		},
		{
			name: "seasonal-naive-two-samples",
			model: hpaplusv1alpha1.Model{Name: "sn", Type: hpaplusv1alpha1.TypeSeasonalNaive,
				SeasonalNaive: &hpaplusv1alpha1.SeasonalNaive{HistorySize: 2, LookAhead: 1000}},
			wantErr: "seasonal naive historySize must be >= 3",
		},
		{
			name: "lightgbm-zero-subsample",
			model: hpaplusv1alpha1.Model{
				Name: "lgb",
				Type: hpaplusv1alpha1.TypeLightGBM,
				LightGBM: &hpaplusv1alpha1.LightGBM{
					HistorySize: 10,
					LookAhead:   1000,
					Lags:        4,
					Subsample:   float64Ptr(0),
				},
			},
			wantErr: "LightGBM subsample must be in (0, 1]",
		},
		{
			name: "lightgbm-zero-colsample",
			model: hpaplusv1alpha1.Model{
				Name: "lgb",
				Type: hpaplusv1alpha1.TypeLightGBM,
				LightGBM: &hpaplusv1alpha1.LightGBM{
					HistorySize:     10,
					LookAhead:       1000,
					Lags:            4,
					ColsampleBytree: float64Ptr(0),
				},
			},
			wantErr: "LightGBM colsampleBytree must be in (0, 1]",
		},
		{
			name: "lightgbm-zero-learning-rate",
			model: hpaplusv1alpha1.Model{
				Name: "lgb",
				Type: hpaplusv1alpha1.TypeLightGBM,
				LightGBM: &hpaplusv1alpha1.LightGBM{
					HistorySize:  10,
					LookAhead:    1000,
					Lags:         4,
					LearningRate: float64Ptr(0),
				},
			},
			wantErr: "LightGBM learningRate must be > 0",
		},
		{
			name: "lightgbm-negative-reg-lambda",
			model: hpaplusv1alpha1.Model{
				Name: "lgb",
				Type: hpaplusv1alpha1.TypeLightGBM,
				LightGBM: &hpaplusv1alpha1.LightGBM{
					HistorySize: 10,
					LookAhead:   1000,
					Lags:        4,
					RegLambda:   float64Ptr(-1),
				},
			},
			wantErr: "LightGBM regLambda must be >= 0",
		},
		{
			name: "lightgbm-negative-reg-alpha",
			model: hpaplusv1alpha1.Model{
				Name: "lgb",
				Type: hpaplusv1alpha1.TypeLightGBM,
				LightGBM: &hpaplusv1alpha1.LightGBM{
					HistorySize: 10,
					LookAhead:   1000,
					Lags:        4,
					RegAlpha:    float64Ptr(-1),
				},
			},
			wantErr: "LightGBM regAlpha must be >= 0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(makeInstance(tt.model))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tt.wantErr, err.Error())
			}
		})
	}
}

func TestValidateAllowsZeroLightGBMRegularization(t *testing.T) {
	instance := makeInstance(hpaplusv1alpha1.Model{
		Name: "lgb",
		Type: hpaplusv1alpha1.TypeLightGBM,
		LightGBM: &hpaplusv1alpha1.LightGBM{
			HistorySize: 10,
			LookAhead:   1000,
			Lags:        4,
			RegLambda:   float64Ptr(0),
			RegAlpha:    float64Ptr(0),
		},
	})

	if err := Validate(instance); err != nil {
		t.Fatalf("expected zero regularization to be valid, got %v", err)
	}
}

func TestValidateAllowsLightGBMUnboundedMaxDepth(t *testing.T) {
	instance := makeInstance(hpaplusv1alpha1.Model{
		Name: "lgb",
		Type: hpaplusv1alpha1.TypeLightGBM,
		LightGBM: &hpaplusv1alpha1.LightGBM{
			HistorySize: 10,
			LookAhead:   1000,
			Lags:        4,
			MaxDepth:    intPtr(-1),
		},
	})

	if err := Validate(instance); err != nil {
		t.Fatalf("expected maxDepth=-1 to be valid, got %v", err)
	}
}

func TestValidateRejectsCPUHistoryModelsWithoutCPUUtilizationMetric(t *testing.T) {
	tests := []struct {
		name    string
		model   hpaplusv1alpha1.Model
		wantErr string
	}{
		{
			name: "linear",
			model: hpaplusv1alpha1.Model{
				Name: "linear",
				Type: hpaplusv1alpha1.TypeLinear,
				Linear: &hpaplusv1alpha1.Linear{
					HistorySize: 4,
					LookAhead:   1000,
				},
			},
			wantErr: "Linear CPU-history prediction requires a CPU resource metric with averageUtilization configured",
		},
		{
			name: "holtwinters",
			model: hpaplusv1alpha1.Model{
				Name: "hw",
				Type: hpaplusv1alpha1.TypeHoltWinters,
				HoltWinters: &hpaplusv1alpha1.HoltWinters{
					Alpha:           float64Ptr(0.3),
					Beta:            float64Ptr(0.2),
					Gamma:           float64Ptr(0.1),
					SeasonalPeriods: 2,
					StoredSeasons:   3,
					Trend:           "add",
					Seasonal:        "add",
				},
			},
			wantErr: "Holt-Winters CPU-history prediction requires a CPU resource metric with averageUtilization configured",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(makeInstanceWithoutMetrics(tt.model))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tt.wantErr, err.Error())
			}
		})
	}
}

// cpuOnlyInstance is makeInstance for a model without request counters.
func cpuOnlyInstance(model hpaplusv1alpha1.Model) *hpaplusv1alpha1.HPAPlus {
	instance := makeInstance(model)
	instance.Spec.Models[0].RequestDemand, instance.Spec.Models[0].CPUOnly = nil, true
	return instance
}

func TestValidateRequiresRequestDemandOrCPUOnly(t *testing.T) {
	model := hpaplusv1alpha1.Model{Name: "lin", Type: hpaplusv1alpha1.TypeLinear, Linear: &hpaplusv1alpha1.Linear{HistorySize: 10, LookAhead: 1000}}
	if err := validateModelBasics(model); err == nil || !strings.Contains(err.Error(), "or cpuOnly: true") {
		t.Fatalf("a model with neither requestDemand nor cpuOnly must be rejected, got %v", err)
	}
	if err := Validate(makeInstance(model)); err != nil {
		t.Fatalf("a model with request demand must be accepted, got %v", err)
	}
	if err := Validate(cpuOnlyInstance(model)); err != nil {
		t.Fatalf("a cpuOnly model must be accepted without request counters, got %v", err)
	}
	both := makeInstance(model)
	both.Spec.Models[0].CPUOnly = true
	if err := Validate(both); err == nil || !strings.Contains(err.Error(), "cannot both be set") {
		t.Fatalf("requestDemand with cpuOnly must be rejected, got %v", err)
	}
}

func TestCPUOnlyNeedsTheDemandSettings(t *testing.T) {
	model := hpaplusv1alpha1.Model{Name: "lin", Type: hpaplusv1alpha1.TypeLinear, Linear: &hpaplusv1alpha1.Linear{HistorySize: 10, LookAhead: 1000}}
	yes, fast, assist := true, 15000, hpaplusv1alpha1.ModeAssist
	for name, change := range map[string]func(*hpaplusv1alpha1.HPAPlus){
		"no syncPeriod":       func(i *hpaplusv1alpha1.HPAPlus) { i.Spec.SyncPeriod = nil },
		"15 s syncPeriod":     func(i *hpaplusv1alpha1.HPAPlus) { i.Spec.SyncPeriod = &fast },
		"no predictivePolicy": func(i *hpaplusv1alpha1.HPAPlus) { i.Spec.Models[0].PredictivePolicy = nil },
		"no predictionMaxAge": func(i *hpaplusv1alpha1.HPAPlus) { i.Spec.Models[0].PredictionMaxAge = nil },
		"reactive on failure": func(i *hpaplusv1alpha1.HPAPlus) {
			i.Spec.PredictionFailurePolicy = hpaplusv1alpha1.PredictionFailureReactive
		},
		"includeHPA unset": func(i *hpaplusv1alpha1.HPAPlus) { i.Spec.IncludeHPA = nil },
		"includeHPA true":  func(i *hpaplusv1alpha1.HPAPlus) { i.Spec.IncludeHPA = &yes },
		"assist mode":      func(i *hpaplusv1alpha1.HPAPlus) { i.Spec.Mode = &assist },
	} {
		t.Run(name, func(t *testing.T) {
			instance := cpuOnlyInstance(model)
			change(instance)
			if err := Validate(instance); err == nil || !strings.Contains(err.Error(), "cpuOnly requires") {
				t.Fatalf("expected a cpuOnly settings error, got %v", err)
			}
		})
	}
}

func TestCPUOnlyAcceptsTheMeasuredLead(t *testing.T) {
	model := hpaplusv1alpha1.Model{Name: "lin", Type: hpaplusv1alpha1.TypeLinear, Linear: &hpaplusv1alpha1.Linear{HistorySize: 10, LookAhead: 1000},
		PredictivePolicy: &hpaplusv1alpha1.PredictivePolicy{ScaleUpLeadFromStartup: true}}
	if err := Validate(cpuOnlyInstance(model)); err != nil {
		t.Fatalf("scaleUpLeadFromStartup must be accepted with cpuOnly, got %v", err)
	}
}

// A setup like the seismic workers: XGBoost on measured CPU, no request counters.
func TestCPUOnlyXGBoostSpecIsValid(t *testing.T) {
	model := hpaplusv1alpha1.Model{Name: "xgb", Type: hpaplusv1alpha1.TypeXGBoost,
		XGBoost: &hpaplusv1alpha1.XGBoost{HistorySize: 60, Lags: 12, LookAhead: 90000, ForecastStrategy: "direct", SeasonalFeatures: true}}
	if err := Validate(cpuOnlyInstance(model)); err != nil {
		t.Fatalf("a cpuOnly XGBoost model must be accepted, got %v", err)
	}
}
