//go:build !linux

package readpreview

import "context"

func ProductSettings(context.Context, bool, string, []ApprovedObject, SettingsTelemetry) (*SettingsSource, func() error, error) {
	return nil, nil, ErrUnsupported
}
