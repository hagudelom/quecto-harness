//go:build !darwin && !linux

package store

import "os"

// homeTrash is not known here.
func homeTrash() string { return "" }

// trashOf finds no trash here, so every folder stays where it is.
func trashOf(string, os.FileInfo) (trashCan, error) { return trashCan{}, errNoTrash }
