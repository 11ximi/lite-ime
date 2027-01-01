//go:build !windows

package voice

import "errors"

func openCaptureDevice() (capture, error) {
	return nil, errors.New("voice: microphone capture requires Windows")
}
