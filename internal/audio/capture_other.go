//go:build !windows && !darwin

package audio

import "errors"

func ListInputDevices() []Device {
	return []Device{{ID: "", Name: "跟随系统默认", IsDefault: true}}
}

func StartCapture(string, ChunkHandler) (Session, error) {
	return nil, errors.ErrUnsupported
}
