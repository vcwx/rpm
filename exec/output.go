package exec

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"time"

	"golang.org/x/sync/errgroup"
)

type outputPipes struct {
	readers []*os.File
	writers []*os.File
	copies  errgroup.Group
}

func (o *outputPipes) connect(cmd *exec.Cmd, stdout io.Writer, stderr io.Writer) error {
	var err error
	if cmd.Stdout, err = o.pipeTo(stdout); err != nil {
		return err
	}
	if stderr == stdout {
		cmd.Stderr = cmd.Stdout
		return nil
	}
	cmd.Stderr, err = o.pipeTo(stderr)
	return err
}

func (o *outputPipes) pipeTo(destination io.Writer) (io.Writer, error) {
	switch destination.(type) {
	case nil, *os.File:
		return destination, nil
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	o.readers = append(o.readers, reader)
	o.writers = append(o.writers, writer)
	o.copies.Go(func() error {
		defer func() { _ = reader.Close() }()
		_, copyErr := io.Copy(destination, reader)
		return copyErr
	})
	return writer, nil
}

func (o *outputPipes) closeWriters() {
	for _, writer := range o.writers {
		_ = writer.Close()
	}
}

func (o *outputPipes) wait() error {
	if err := o.copies.Wait(); !errors.Is(err, os.ErrDeadlineExceeded) {
		return err
	}
	return nil
}

func (o *outputPipes) abandon() {
	for _, reader := range o.readers {
		_ = reader.SetReadDeadline(time.Now())
	}
}
