package id

// SubjectCategory classifies the subject of a token as a human or an agent acting as itself.
type SubjectCategory string

const (
	SubjectCategoryHuman SubjectCategory = "human"
	SubjectCategoryAgent SubjectCategory = "agent"
)
