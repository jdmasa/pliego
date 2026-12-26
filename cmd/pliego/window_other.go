//go:build !windows

package main

import "errors"

var errNoWebView = errors.New("the desktop window is only available on Windows")

func windowSupported() bool       { return false }
func singleInstance() bool        { return true }
func showError(string)            {}
func openWindow(url string) error { return errNoWebView }
