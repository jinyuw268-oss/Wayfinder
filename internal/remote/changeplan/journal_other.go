//go:build !linux

package changeplan

// Never degrade to an in-memory production journal on other platforms.
func CreateLabJournal(string) error { return ErrOff }

func OpenLab(_ string, enabled bool, _ LabBackend, _ Authz, _ CheckDeviceConfirmation) (*Engine, func() error, error) {
	if !enabled {
		e, err := newEngine(false, nil, nil, nil, nil)
		return e, func() error { return nil }, err
	}
	return nil, nil, ErrOff
}
