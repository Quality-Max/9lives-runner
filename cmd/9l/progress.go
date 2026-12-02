package main

import "io"

// progressStream remembers a broken output without affecting the run verdict.
// The run store serializes writes and stops mirroring at the first error.
type progressStream struct {
	out    io.Writer
	failed bool
}

func (s *progressStream) Write(line []byte) (int, error) {
	n, err := s.out.Write(line)
	if err == nil && n != len(line) {
		err = io.ErrShortWrite
	}
	s.failed = err != nil
	return n, err
}
