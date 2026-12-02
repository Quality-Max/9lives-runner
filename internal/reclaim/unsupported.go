//go:build !darwin && !linux

package reclaim

import (
	"errors"
	"os"
	"time"
)

const Supported = false

func newScratch(kind Kind, _ string) (*Scratch, error) { return fallbackScratch(kind) }

func Sweep(time.Time, bool) (Report, error)              { return Report{}, errors.ErrUnsupported }
func OpenDirectory(string) (*os.Root, error)             { return nil, errors.ErrUnsupported }
func OpenChild(*os.Root, string, bool) (*os.Root, error) { return nil, errors.ErrUnsupported }
func Lock(*os.Root) (*os.File, error)                    { return nil, errors.ErrUnsupported }
func LeaseBusy(error) bool                               { return false }
func ReadFile(*os.Root, string, int64) ([]byte, os.FileInfo, error) {
	return nil, nil, errors.ErrUnsupported
}
func FileInfo(*os.Root, string) (os.FileInfo, error) { return nil, errors.ErrUnsupported }
func CreateFile(*os.Root, string, []byte) error      { return errors.ErrUnsupported }
