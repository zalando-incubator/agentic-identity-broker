package quality

type phase int

const (
	phaseQueued phase = iota
	phaseRunning
	phaseDone
)

func Label(p phase) string {
	switch p { // want exhaustive `missing cases in expression switch: phaseDone`
	case phaseQueued:
		return "queued"
	case phaseRunning:
		return "running"
	}
	return ""
}

func Finished(p phase) bool {
	switch p {
	case phaseDone:
		return true
	default:
		return false
	}
}
