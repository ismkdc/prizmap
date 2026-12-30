package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"unicode"
)

type Logo struct {
	Key string
}

type Logos map[string]Logo

func operatorID(name string) string {
	if i := strings.LastIndex(name, "("); i > 0 {
		name = name[:i]
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, foldOperator(name))
}

func LoadLogos(path string) (Logos, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var names map[string]Logo
	if err := json.Unmarshal(raw, &names); err != nil {
		return nil, err
	}
	logos := Logos{}
	for name, logo := range names {
		logos[operatorID(name)] = logo
	}
	return logos, nil
}

func (l Logos) Apply(stations []Station) []byte {
	var pins bytes.Buffer
	for i := range stations {
		s := &stations[i]
		if s.Operator == "" {
			continue
		}
		logo := l[operatorID(s.Operator)]
		if s.Name == "" {
			s.Name = s.Operator
		} else if !strings.Contains(operatorID(s.Name), operatorID(s.Operator)) {
			s.Name = s.Operator + " – " + s.Name
		}
		if logo.Key == "" {
			continue
		}
		fmt.Fprintf(&pins, "%.6f %.6f %s\n", s.Lat, s.Lng, logo.Key)
	}
	return pins.Bytes()
}
