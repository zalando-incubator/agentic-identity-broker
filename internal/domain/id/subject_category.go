package id

// SubjectCategory classifies the subject of a token as a human or an agent acting as itself.
type SubjectCategory string

const (
	// SubjectCategoryHuman means the subject token speaks for a user.
	SubjectCategoryHuman SubjectCategory = "human"
	// SubjectCategoryAgent means the subject token is an agent's own token, so the agent acts as itself.
	SubjectCategoryAgent SubjectCategory = "agent"
)
