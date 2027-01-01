package com

import (
	"testing"

	"golang.org/x/sys/windows"
)

// A shortcut in memory, as launch.CreateShortcut makes it: creation, a method with a text, a second interface.
func TestShellLink(t *testing.T) {
	defer Start()()
	zeros := [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}
	class, link, file := windows.GUID{Data1: 0x00021401, Data4: zeros}, windows.GUID{Data1: 0x000214F9, Data4: zeros}, windows.GUID{Data1: 0x0000010B, Data4: zeros}
	o, err := Create(&class, &link)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Release()
	if err := o.SetText(7, "Omnitalon"); err != nil { // SetDescription
		t.Error(err)
	}
	f, err := o.As(&file)
	if err != nil {
		t.Fatal(err)
	}
	f.Release()
	if _, err := o.As(&class); err == nil {
		t.Error("an interface that the object does not have")
	}
}
