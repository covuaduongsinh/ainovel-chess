package domain

// FoundationAuditIssue là vấn đề nhất quán liên tệp mà Architect nêu về thiết định nền tảng đã ghi đĩa.
type FoundationAuditIssue struct {
	Artifact    string `json:"artifact"`
	Description string `json:"description"`
	Evidence    string `json:"evidence"`
	Suggestion  string `json:"suggestion,omitempty"`
}

// FoundationAudit ghi lại một lần mô hình rà soát thiết định nền tảng ở phiên bản xác định.
type FoundationAudit struct {
	Fingerprint string                 `json:"fingerprint"`
	Ready       bool                   `json:"ready"`
	Summary     string                 `json:"summary"`
	Issues      []FoundationAuditIssue `json:"issues"`
}
