package gateway

const (
	presenceAnimatorPrimaryLayers = 3 // Legs, UpperBody, LeftArm. The other two layers are synchronized by Unity.
	presenceAnimatorFloats        = 16
	presenceAnimatorWeights       = 4 // The base layer is always evaluated at weight one.
	presenceAnimatorExtraFlags    = 7
)

type presenceAnimatorState struct {
	State uint32   `json:"state"`
	Phase *float64 `json:"phase"`
}

func (s presenceAnimatorState) valid() bool {
	return s.State != 0 && s.Phase != nil && *s.Phase >= 0 && *s.Phase <= 1
}

type presenceAnimatorLayer struct {
	presenceAnimatorState
	Next *presenceAnimatorState `json:"next,omitempty"`
}

type presenceNativeAnimation struct {
	Layers       []*presenceAnimatorLayer `json:"layers"`
	Floats       []float64                `json:"floats"`
	Weights      []float64                `json:"weights"`
	Flags        uint8                    `json:"flags"`
	BoatPose     int8                     `json:"boatPose"`
	BoxingAction int8                     `json:"boxingAction"`
}

func (a presenceNativeAnimation) valid() bool {
	if len(a.Layers) != presenceAnimatorPrimaryLayers || len(a.Floats) != presenceAnimatorFloats ||
		len(a.Weights) != presenceAnimatorWeights || a.Flags >= 1<<presenceAnimatorExtraFlags {
		return false
	}
	if a.Layers[0] == nil || a.Layers[1] == nil {
		return false
	}
	for _, layer := range a.Layers {
		if layer != nil && (!layer.valid() || (layer.Next != nil && !layer.Next.valid())) {
			return false
		}
	}
	for _, value := range a.Floats {
		if value < -64 || value > 64 {
			return false
		}
	}
	for _, weight := range a.Weights {
		if weight < 0 || weight > 1 {
			return false
		}
	}
	return true
}
