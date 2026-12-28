// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/form"
)

// How a field may be filled in, beside typing it.
//
// Each is an ordinary field with a hand from the device, so that where the
// device has none it is typed, or a picture is chosen, and everything else
// that reads a line or a file reads these.
const (
	// ByScan reads a line from a barcode or a QR code.
	ByScan = "scan"
	// ByPlace fills a line in with where somebody is: a latitude and a
	// longitude, to about a metre.
	ByPlace = "place"
	// BySign draws a signature, which is kept as the picture it is.
	BySign = "sign"
)

func checkBy(fl form.Field) error {
	switch fl.By {
	case "":
	case ByScan, ByPlace:
		if fl.Kind != form.Line {
			return fmt.Errorf("is filled in by %s and is of the kind %s; it is a line", fl.By, fl.Kind)
		}
	case BySign:
		if fl.Kind != form.File || len(fl.Accept) != 1 || fl.Accept[0] != "image" {
			return errors.New(`is signed; a signature is of the kind file and accepts ["image"]`)
		}
	default:
		return fmt.Errorf("is filled in by %q; it is %s, %s or %s", fl.By, ByScan, ByPlace, BySign)
	}
	return nil
}

// placed holds what was typed for a place to being one, and writes it one way.
func (c *Collection) placed(values map[string]string) error {
	for name, v := range values {
		fl, _ := c.Field(name)
		if fl.By != ByPlace || strings.TrimSpace(v) == "" {
			continue
		}
		at, err := Place(v)
		if err != nil {
			return fmt.Errorf("%s %w", fl.Label, err)
		}
		values[name] = at
	}
	return nil
}

// Place is a latitude and a longitude as a record keeps them.
func Place(v string) (string, error) {
	lat, lon, two := strings.Cut(v, ",")
	a, wrong := strconv.ParseFloat(strings.TrimSpace(lat), 64)
	o, also := strconv.ParseFloat(strings.TrimSpace(lon), 64)
	// Written so that what is no number is outside them.
	if !two || wrong != nil || also != nil || !(a >= -90 && a <= 90 && o >= -180 && o <= 180) {
		return "", errors.New("is a place as two numbers, north and east, such as 51.50335, -0.11965")
	}
	return strconv.FormatFloat(a, 'f', 5, 64) + ", " + strconv.FormatFloat(o, 'f', 5, 64), nil
}
