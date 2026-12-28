package command

import "os"

func osPipe() (*os.File, *os.File, error) { return os.Pipe() }

// swapStderr points os.Stderr at the file and returns what puts it back.
func swapStderr(f *os.File) func() {
	previous := os.Stderr
	os.Stderr = f

	return func() { os.Stderr = previous }
}
