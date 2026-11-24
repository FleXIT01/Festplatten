package disk

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

// ParsePlist dekodiert eine XML-Property-List (z. B. von diskutil) in
// map[string]interface{}, []interface{}, string, int64, float64, bool, []byte.
func ParsePlist(data []byte) (interface{}, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local != "plist" {
			return plistValue(dec, se)
		}
	}
}

func plistValue(dec *xml.Decoder, se xml.StartElement) (interface{}, error) {
	switch se.Name.Local {
	case "dict":
		m := map[string]interface{}{}
		key := ""
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "key" {
					var s string
					if err := dec.DecodeElement(&s, &t); err != nil {
						return nil, err
					}
					key = s
					continue
				}
				v, err := plistValue(dec, t)
				if err != nil {
					return nil, err
				}
				m[key] = v
			case xml.EndElement:
				return m, nil
			}
		}
	case "array":
		var arr []interface{}
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				v, err := plistValue(dec, t)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			case xml.EndElement:
				return arr, nil
			}
		}
	case "true", "false":
		if err := dec.Skip(); err != nil {
			return nil, err
		}
		return se.Name.Local == "true", nil
	default:
		var s string
		if err := dec.DecodeElement(&s, &se); err != nil {
			return nil, err
		}
		s = strings.TrimSpace(s)
		switch se.Name.Local {
		case "integer":
			v, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				u, err2 := strconv.ParseUint(s, 10, 64)
				if err2 != nil {
					return nil, fmt.Errorf("plist integer: %v", err)
				}
				return int64(u), nil
			}
			return v, nil
		case "real":
			return strconv.ParseFloat(s, 64)
		case "data":
			return base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
		}
		return s, nil
	}
}

// PlistString liest einen String-Schlüssel.
func PlistString(m map[string]interface{}, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

// PlistInt liest einen Integer-Schlüssel.
func PlistInt(m map[string]interface{}, k string) int64 {
	if v, ok := m[k].(int64); ok {
		return v
	}
	return 0
}

// PlistBool liest einen Bool-Schlüssel.
func PlistBool(m map[string]interface{}, k string) (bool, bool) {
	v, ok := m[k].(bool)
	return v, ok
}
