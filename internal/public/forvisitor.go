// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"errors"
	"io/fs"
	"os"
)

// forVisitor is what a visitor reads of an error. What is wrong with what they
// sent is said as it is. What went wrong on this computer is not: its words
// name the folders the site is kept in, and with the disk full anybody who
// wrote to the site was shown them (SP 800-53 SI-11, ASVS 5.0 V16.5).
func forVisitor(err error) string {
	var file *fs.PathError
	var link *os.LinkError
	var call *os.SyscallError
	if errors.As(err, &file) || errors.As(err, &link) || errors.As(err, &call) {
		return "that could not be kept just now; please try again later"
	}
	return err.Error()
}
