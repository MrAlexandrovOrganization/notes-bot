package pomodoro

// Pointers distinguish required false and zero from absent JSON fields.
type Timer struct {
	Durations struct {
		Focus int `json:"focus"`
		Short int `json:"shortBreak"`
		Long  int `json:"longBreak"`
		Cycle int `json:"cycle"`
	} `json:"durations"`
	Automatic *bool    `json:"automatic"`
	Phase     string   `json:"phase"`
	Count     *int     `json:"count"`
	Deadline  *float64 `json:"deadline,omitempty"`
	Paused    *float64 `json:"paused,omitempty"`
}

func (t Timer) Valid() bool {
	d := t.Durations
	if d.Cycle < 1 || d.Cycle > 12 || t.Automatic == nil || t.Count == nil || *t.Count < 0 ||
		*t.Count > d.Cycle || (*t.Count == d.Cycle) != (t.Phase == "longBreak") {
		return false
	}
	for _, minutes := range []int{d.Focus, d.Short, d.Long} {
		if minutes < 1 || minutes > 120 {
			return false
		}
	}
	minutes := d.Focus
	switch t.Phase {
	case "focus":
	case "shortBreak":
		if *t.Count == 0 {
			return false
		}
		minutes = d.Short
	case "longBreak":
		minutes = d.Long
	default:
		return false
	}
	if t.Deadline != nil {
		// Expired deadlines are valid, including for a suspended device.
		return t.Paused == nil && *t.Deadline > 0 && *t.Deadline < 253402300800 // before year 10000
	}
	return t.Paused == nil || *t.Paused > 0 && *t.Paused <= float64(minutes*60)
}
