// Package e2e runs the gpuzap binary end to end. Its tests drive the
// fakenvidia emulator by default. With GPUZAP_E2E_VENDOR=nvidia they drive
// this machine's NVIDIA GPUs as root, and reset them; see TESTING.md.
package e2e
