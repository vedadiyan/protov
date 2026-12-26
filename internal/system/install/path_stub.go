//go:build !windows

package install

// EnsureInUserPath does nothing on this system.
func EnsureInUserPath(protoPath string) error {
	return nil
}
