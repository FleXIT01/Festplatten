// Package plist liest Property-Listen in der XML-Form, so wie sie Apple und die Paketverwaltung von Void Linux schreiben.
package plist

import (
	"encoding/base64"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
)

// ErrFormat: keine lesbare Property-Liste.
var ErrFormat = errors.New("keine lesbare Property-Liste")

const maxDepth = 32

// Dict ist ein Wörterbuch. Werte sind string, int64, bool, []byte, []any oder Dict.
type Dict map[string]any

// Str gibt den Text zu k zurück, leer, wenn es keinen gibt.
func (d Dict) Str(k string) string { s, _ := d[k].(string); return s }

// Int gibt die Zahl zu k zurück, sonst 0.
func (d Dict) Int(k string) int64 { n, _ := d[k].(int64); return n }

// Dict gibt das Wörterbuch zu k zurück, nil, wenn es keines gibt.
func (d Dict) Dict(k string) Dict { x, _ := d[k].(Dict); return x }

// Strings gibt alle Texte der Liste zu k zurück.
func (d Dict) Strings(k string) []string {
	l, _ := d[k].([]any)
	var out []string
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// Dicts gibt alle Wörterbücher der Liste zu k zurück.
func (d Dict) Dicts(k string) []Dict {
	l, _ := d[k].([]any)
	var out []Dict
	for _, x := range l {
		if s, ok := x.(Dict); ok {
			out = append(out, s)
		}
	}
	return out
}

// Parse liest eine Liste, deren oberstes Element ein Wörterbuch ist.
func Parse(r io.Reader) (Dict, error) {
	out := Dict{}
	err := Each(r, func(k string, v any) { out[k] = v })
	return out, err
}

// Each ruft fn für jeden Eintrag des obersten Wörterbuchs auf. So passt auch eine sehr große Liste in wenig Speicher.
func Each(r io.Reader, fn func(key string, v any)) error {
	p := &parser{xml.NewDecoder(r)}
	for {
		t, err := p.d.Token()
		if err != nil {
			return ErrFormat
		}
		if s, ok := t.(xml.StartElement); ok {
			if s.Name.Local == "plist" {
				continue
			}
			if s.Name.Local != "dict" {
				return ErrFormat
			}
			return p.dict(fn, 0)
		}
	}
}

type parser struct{ d *xml.Decoder }

// start liefert den Anfang des nächsten Elements, nil am Ende des umgebenden.
func (p *parser) start() (*xml.StartElement, error) {
	for {
		t, err := p.d.Token()
		if err != nil {
			return nil, ErrFormat
		}
		switch t := t.(type) {
		case xml.StartElement:
			return &t, nil
		case xml.EndElement:
			return nil, nil
		}
	}
}

func (p *parser) text() (string, error) {
	var b strings.Builder
	for {
		t, err := p.d.Token()
		if err != nil {
			return "", ErrFormat
		}
		switch t := t.(type) {
		case xml.CharData:
			b.Write(t)
		case xml.StartElement:
			return "", ErrFormat
		case xml.EndElement:
			return b.String(), nil
		}
	}
}

func (p *parser) dict(fn func(string, any), depth int) error {
	for {
		s, err := p.start()
		if err != nil || s == nil {
			return err
		}
		if s.Name.Local != "key" {
			return ErrFormat
		}
		k, err := p.text()
		if err != nil {
			return err
		}
		if s, err = p.start(); err != nil {
			return err
		}
		if s == nil {
			return ErrFormat
		}
		v, err := p.value(s, depth+1)
		if err != nil {
			return err
		}
		fn(k, v)
	}
}

func (p *parser) value(s *xml.StartElement, depth int) (any, error) {
	if depth > maxDepth {
		return nil, ErrFormat
	}
	switch s.Name.Local {
	case "dict":
		d := Dict{}
		err := p.dict(func(k string, v any) { d[k] = v }, depth)
		return d, err
	case "array":
		l := []any{}
		for {
			s, err := p.start()
			if err != nil || s == nil {
				return l, err
			}
			v, err := p.value(s, depth+1)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
		}
	}
	t, err := p.text()
	if err != nil {
		return nil, err
	}
	switch s.Name.Local {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "integer":
		n, err := strconv.ParseInt(strings.TrimSpace(t), 0, 64)
		if err != nil {
			return nil, ErrFormat
		}
		return n, nil
	case "data":
		b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(t), ""))
		if err != nil {
			return nil, ErrFormat
		}
		return b, nil
	}
	return t, nil
}
