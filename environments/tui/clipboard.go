package envtui

import (
	"io"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/x/ansi"
)

func copyToClipboard(terminal io.Writer, text string) error {
	_, terminalErr := io.WriteString(terminal, ansi.SetSystemClipboard(text))
	if clipboard.WriteAll(text) == nil {
		return nil
	}
	return terminalErr
}
