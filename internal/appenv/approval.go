package appenv

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	ApprovalVersion    = 1
	PreparationVersion = 1

	maxRecordBytes = 1 << 20
	maxApproval    = 30 * 24 * time.Hour

	approvalDomain    = "9l.app-environment-approval/1"
	preparationDomain = "9l.app-environment-preparation/1"

	// ProviderLocal is the only provider that takes uncommitted inputs and
	// needs no tenant: the operator's own machine.
	ProviderLocal = "local"
)

var tenantID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,79}$`)

// Target is where an approval applies. Tenant is the opaque identifier a
// hosted service gives one customer boundary; it is empty only locally.
type Target struct {
	Provider string `json:"provider"`
	Tenant   string `json:"tenant,omitempty"`
}

func (t Target) validate() error {
	if !namePattern.MatchString(t.Provider) {
		return reject("invalid-target", "target.provider")
	}
	if (t.Tenant == "") != (t.Provider == ProviderLocal) || (t.Tenant != "" && !tenantID.MatchString(t.Tenant)) {
		return reject("invalid-target", "target.tenant")
	}
	return nil
}

// Approval records that a reviewer accepted exact inputs for one target.
// It is not signed and does not name the reviewer: whoever stores it
// authenticates the reviewer and protects the record.
type Approval struct {
	Version      int       `json:"version"`
	Target       Target    `json:"target"`
	Inputs       Inputs    `json:"inputs"`
	InputsSHA256 string    `json:"inputsSHA256"`
	ApprovedAt   time.Time `json:"approvedAt"`
	ExpiresAt    time.Time `json:"expiresAt"`
}

// Approve records a decision the caller has already obtained.
func Approve(inputs Inputs, target Target, now time.Time, validFor time.Duration) (Approval, error) {
	now = now.UTC().Truncate(time.Second)
	a := Approval{ApprovalVersion, target, inputs, inputs.Digest(), now, now.Add(validFor.Truncate(time.Second))}
	return a, a.validate()
}

// ParseApproval reads a stored approval. Its inputs must match its digest.
func ParseApproval(raw []byte) (Approval, error) {
	var a Approval
	if err := decodeClosed(raw, maxRecordBytes, ApprovalVersion, &a); err != nil {
		return Approval{}, err
	}
	if err := a.validate(); err != nil {
		return Approval{}, err
	}
	return a, nil
}

func (a Approval) validate() error {
	if a.Version != ApprovalVersion {
		return reject("unsupported-version", "version")
	}
	if err := a.Target.validate(); err != nil {
		return err
	}
	if err := a.Inputs.validate(); err != nil {
		return err
	}
	if a.InputsSHA256 != a.Inputs.Digest() {
		return reject("digest-mismatch", "inputsSHA256")
	}
	if a.Target.Provider != ProviderLocal && len(a.Inputs.Uncommitted) > 0 {
		return reject("uncommitted-input", "inputs.uncommitted")
	}
	if !wholeUTC(a.ApprovedAt) || !wholeUTC(a.ExpiresAt) || !a.ExpiresAt.After(a.ApprovedAt) || a.ExpiresAt.Sub(a.ApprovedAt) > maxApproval {
		return reject("invalid-time", "expiresAt")
	}
	return nil
}

// Digest is the identity a preparation records.
func (a Approval) Digest() string { return digest(approvalDomain, a) }

// Authorize checks a fresh capture against the approval. The error for a
// changed input names what changed, never a digest or value.
func (a Approval) Authorize(current Inputs, target Target, now time.Time) error {
	if err := a.validate(); err != nil {
		return err
	}
	// The error below names changed services and paths, so they must be valid
	// identifiers first.
	if err := current.validate(); err != nil {
		return err
	}
	if a.Target != target {
		return reject("approval-target", "target")
	}
	if now.Before(a.ApprovedAt) || !now.Before(a.ExpiresAt) {
		return reject("approval-expired", "expiresAt")
	}
	if current.Digest() != a.InputsSHA256 {
		return reject("approval-stale", strings.Join(a.Inputs.changes(current), ","))
	}
	return nil
}

// changes names the identities that differ, at most 20. Both captures must
// be valid: the names become part of an error.
func (i Inputs) changes(current Inputs) []string {
	var changes []string
	note := func(differs bool, name string) {
		if differs && len(changes) < 20 && !slices.Contains(changes, name) {
			changes = append(changes, name)
		}
	}
	note(i.Engine != current.Engine, "engine")
	note(i.Platform != current.Platform, "platform")
	note(i.Commit != current.Commit, "commit")
	note(i.Recipe != current.Recipe, "recipe")
	differing(i.Contexts, current.Contexts, func(c ContextIdentity) { note(true, "context:"+c.Service) })
	differing(i.Files, current.Files, func(f FileIdentity) { note(true, "file:"+f.Path) })
	differing(i.Images, current.Images, func(m ImageIdentity) { note(true, "image:"+m.Service) })
	differing(i.Uncommitted, current.Uncommitted, func(u Uncommitted) { note(true, "uncommitted:"+u.Path) })
	if len(changes) == 0 && i.Digest() != current.Digest() {
		changes = append(changes, "order")
	}
	return changes
}

func differing[T comparable](a, b []T, visit func(T)) {
	for _, item := range a {
		if !slices.Contains(b, item) {
			visit(item)
		}
	}
	for _, item := range b {
		if !slices.Contains(a, item) {
			visit(item)
		}
	}
}

// Artifact is the immutable image one service and its steps run.
type Artifact struct {
	Service string `json:"service"`
	Digest  string `json:"digest"`
}

// Preparation binds built artifacts to the approval that authorized the
// build. A build runs repository code, so approval comes first and cannot
// contain the resulting digests; this record closes that gap before start.
type Preparation struct {
	Version        int        `json:"version"`
	Target         Target     `json:"target"`
	ApprovalSHA256 string     `json:"approvalSHA256"`
	InputsSHA256   string     `json:"inputsSHA256"`
	RecipeSHA256   string     `json:"recipeSHA256"`
	Artifacts      []Artifact `json:"artifacts"`
	PreparedAt     time.Time  `json:"preparedAt"`
}

// Prepared records the artifacts a provider built under an approval that
// still authorizes the current inputs.
func Prepared(a Approval, current Inputs, target Target, artifacts []Artifact, now time.Time) (Preparation, error) {
	if err := a.Authorize(current, target, now); err != nil {
		return Preparation{}, err
	}
	p := Preparation{PreparationVersion, target, a.Digest(), a.InputsSHA256, a.Inputs.Recipe.SHA256, slices.Clone(artifacts), now.UTC().Truncate(time.Second)}
	slices.SortFunc(p.Artifacts, func(a, b Artifact) int { return strings.Compare(a.Service, b.Service) })
	if err := p.validate(); err != nil {
		return Preparation{}, err
	}
	return p, p.matches(a)
}

// ParsePreparation reads a stored preparation.
func ParsePreparation(raw []byte) (Preparation, error) {
	var p Preparation
	if err := decodeClosed(raw, maxRecordBytes, PreparationVersion, &p); err != nil {
		return Preparation{}, err
	}
	if err := p.validate(); err != nil {
		return Preparation{}, err
	}
	return p, nil
}

func (p Preparation) validate() error {
	if p.Version != PreparationVersion {
		return reject("unsupported-version", "version")
	}
	if err := p.Target.validate(); err != nil {
		return err
	}
	for _, value := range []string{p.ApprovalSHA256, p.InputsSHA256, p.RecipeSHA256} {
		if !sha256Hex.MatchString(value) {
			return reject("invalid-digest", "preparation")
		}
	}
	if len(p.Artifacts) == 0 || len(p.Artifacts) > maxServices {
		return reject("invalid-count", "artifacts")
	}
	for i, artifact := range p.Artifacts {
		hex, ok := strings.CutPrefix(artifact.Digest, "sha256:")
		if !ok || !sha256Hex.MatchString(hex) {
			return reject("artifact-not-pinned", indexed("artifacts", i))
		}
		if !namePattern.MatchString(artifact.Service) || (i > 0 && p.Artifacts[i-1].Service >= artifact.Service) {
			return reject("invalid-name", indexed("artifacts", i))
		}
	}
	if !wholeUTC(p.PreparedAt) {
		return reject("invalid-time", "preparedAt")
	}
	return nil
}

// Digest is the identity an environment records.
func (p Preparation) Digest() string { return digest(preparationDomain, p) }

// matches requires one artifact for every approved service, and for a
// service that runs a published image exactly the approved digest.
func (p Preparation) matches(a Approval) error {
	if p.ApprovalSHA256 != a.Digest() || p.InputsSHA256 != a.InputsSHA256 || p.RecipeSHA256 != a.Inputs.Recipe.SHA256 || p.Target != a.Target {
		return reject("preparation-stale", "approvalSHA256")
	}
	if p.PreparedAt.Before(a.ApprovedAt) || !p.PreparedAt.Before(a.ExpiresAt) {
		return reject("preparation-stale", "preparedAt")
	}
	want := map[string]string{}
	for _, context := range a.Inputs.Contexts {
		want[context.Service] = ""
	}
	for _, image := range a.Inputs.Images {
		if image.Role == ImageService {
			_, want[image.Service], _ = strings.Cut(image.Reference, "@")
		}
	}
	for i, artifact := range p.Artifacts {
		pinned, ok := want[artifact.Service]
		if !ok || (pinned != "" && pinned != artifact.Digest) {
			return reject("artifact-mismatch", indexed("artifacts", i))
		}
	}
	if len(want) != len(p.Artifacts) {
		return reject("artifact-mismatch", "artifacts")
	}
	return nil
}

// wholeUTC also bounds the year, which JSON cannot encode beyond 9999.
func wholeUTC(t time.Time) bool {
	return !t.IsZero() && t.Year() >= 1 && t.Year() <= 9999 && t.Location() == time.UTC && t.Nanosecond() == 0
}
