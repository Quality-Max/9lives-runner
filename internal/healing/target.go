package healing

// TargetReview describes the repaired action independently of the verification
// verdict. The source locators are shown by the repair diff.
type TargetReview struct {
	Version        int             `json:"version"`
	RunID          string          `json:"runId,omitempty"`
	JobID          string          `json:"jobId,omitempty"`
	AttemptID      string          `json:"attemptId,omitempty"`
	Receipt        string          `json:"receipt,omitempty"`
	Action         ActionLocation  `json:"action"`
	ObservedLine   int             `json:"observedLine,omitempty"`
	ObservedColumn int             `json:"observedColumn,omitempty"`
	OriginalTarget string          `json:"originalTarget"`
	Status         string          `json:"status"`
	Target         *ObservedTarget `json:"target,omitempty"`
	Artifact       string          `json:"artifact,omitempty"`
	VisualTrace    string          `json:"visualTrace,omitempty"`
}

type ObservedTarget struct {
	Tag              string         `json:"tag"`
	Role             string         `json:"role,omitempty"`
	Name             string         `json:"name,omitempty"`
	SemanticAncestor bool           `json:"semanticAncestor,omitempty"`
	Key              *TargetKey     `json:"key,omitempty"`
	ContextStatus    string         `json:"contextStatus"`
	Context          *TargetContext `json:"context,omitempty"`
}

type TargetContext struct {
	Kind string     `json:"kind"`
	Key  *TargetKey `json:"key,omitempty"`
	Name string     `json:"name,omitempty"`
}

// TargetKey was unique in the observed document or shadow root. Its semantic
// stability across runs is an application contract, not inferred by capture.
type TargetKey struct {
	Attribute string `json:"attribute"`
	Value     string `json:"value"`
	Scope     string `json:"scope"`
}
