package main

import (
	"os"
	"sync"

	"golang.org/x/sys/windows"
)

var french = sync.OnceValue(func() bool {
	tags, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	return err == nil && len(tags) > 0 && isFrench(tags[0])
})

// tellError shows a message that ends the program. The build without a console has nowhere to write it but a window.
func tellError(text string) {
	if h, err := windows.GetStdHandle(windows.STD_ERROR_HANDLE); err == nil && h != 0 && h != windows.InvalidHandle {
		if _, err := os.Stderr.WriteString(text + "\n"); err == nil {
			return
		}
	}
	body, err1 := windows.UTF16PtrFromString(text)
	title, err2 := windows.UTF16PtrFromString("Omnitalon")
	if err1 == nil && err2 == nil {
		windows.MessageBox(0, body, title, windows.MB_OK|windows.MB_ICONERROR)
	}
}
