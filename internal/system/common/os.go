package common

import (
	"runtime"
)

// OS is an operating system.
type OS string

// ARCH is a processor architecture.
type ARCH string

const (
	// OS_WINDOWS is Windows.
	OS_WINDOWS OS = "windows"
	// OS_DARWIN is macOS.
	OS_DARWIN OS = "darwin"
	// OS_LINUX is Linux.
	OS_LINUX OS = "linux"
	// OS_OTHER is any other operating system.
	OS_OTHER OS = "other"
)

const (
	// ARCH_AMD64 is x86 with 64 bits.
	ARCH_AMD64 ARCH = "amd64"
	// ARCH_ARM is ARM with 32 bits.
	ARCH_ARM ARCH = "arm"
	// ARCH_ARM64 is ARM with 64 bits.
	ARCH_ARM64 ARCH = "arm64"
	// ARCH_OTHER is any other architecture.
	ARCH_OTHER ARCH = "other"
)

// GetOS returns the current operating system.
func GetOS() OS {
	switch runtime.GOOS {
	case "windows":
		{
			return OS_WINDOWS
		}
	case "darwin":
		{
			return OS_DARWIN
		}
	case "linux":
		{
			return OS_LINUX
		}
	default:
		{
			return OS_OTHER
		}
	}
}

// GetArch returns the current architecture.
func GetArch() ARCH {
	switch runtime.GOARCH {
	case "amd64":
		{
			return ARCH_AMD64
		}
	case "arm64":
		{
			return ARCH_ARM64
		}
	case "arm":
		{
			return ARCH_ARM
		}
	default:
		{
			return ARCH_OTHER
		}
	}
}
