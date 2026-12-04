package runner

// BrowserOrigins is the SDK worker's bounded observation of a single test retry.
type BrowserOrigins struct {
	TestID    string          `json:"testId"`
	Retry     int             `json:"retry"`
	Origins   []BrowserOrigin `json:"origins"`
	Truncated bool            `json:"truncated"`
	Blocked   bool            `json:"blocked"`
}

type BrowserOrigin struct {
	Origin  string `json:"origin"`
	Count   int    `json:"count"`
	Blocked int    `json:"blocked"`
}
