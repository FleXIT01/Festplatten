package loopdev

import "errors"

// ErrUnavailable: Loop-Geräte lassen sich hier nicht benutzen (keine Rechte oder nicht im Kernel).
var ErrUnavailable = errors.New("Loop-Geräte nicht verfügbar")
