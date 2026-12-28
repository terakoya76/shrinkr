package report

import "github.com/terakoya76/shrinkr/internal/plan"

type Action int

const (
	ActionCompressed Action = iota
	ActionCopied
	ActionSkipped
	ActionFailed
)

func (a Action) String() string {
	switch a {
	case ActionCompressed:
		return "compressed"
	case ActionCopied:
		return "copied"
	case ActionSkipped:
		return "skipped"
	case ActionFailed:
		return "failed"
	default:
		return "unknown"
	}
}

type Result struct {
	Job     plan.Job
	Action  Action
	DstSize int64
	Reason  string
	Err     error
}
