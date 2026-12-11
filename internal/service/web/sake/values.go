package sake

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/soapxml"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// valueTypes maps request elements to field types, in upstream's lookup order.
var valueTypes = []struct{ element, typ string }{
	{"asciiStringValue", "ascii"}, {"unicodeStringValue", "unicode"}, {"byteValue", "byte"},
	{"shortValue", "short"}, {"intValue", "int"}, {"floatValue", "float"},
	{"booleanValue", "boolean"}, {"dateAndTimeValue", "datetime"}, {"binaryDataValue", "binary"},
}

func elementFor(typ string) string {
	for _, v := range valueTypes {
		if v.typ == typ {
			return v.element
		}
	}
	return ""
}

var errValue = errors.New("sake: bad record value")

// parseRecordField reads a <RecordField> (InputHelper.GetRecordEntry).
func parseRecordField(rf *soapxml.Element) (string, storage.SakeField, error) {
	name := rf.Child(NSRequest, "name")
	value := rf.Child(NSRequest, "value")
	if name == nil || value == nil || !name.HasText {
		return "", storage.SakeField{}, errValue
	}
	for _, vt := range valueTypes {
		typed := value.Child(NSRequest, vt.element)
		if typed == nil {
			continue
		}
		inner := typed.Child(NSRequest, "value")
		if inner == nil {
			return "", storage.SakeField{}, errValue
		}
		f, err := parseValue(vt.typ, inner)
		return name.Text, f, err
	}
	return "", storage.SakeField{}, errValue
}

func parseValue(typ string, e *soapxml.Element) (storage.SakeField, error) {
	f := storage.SakeField{Type: typ}
	switch typ {
	case "ascii", "unicode", "binary":
		f.Value, f.Null = e.Text, !e.HasText
	case "byte", "short", "int":
		v, err := soapxml.Int(e.Text)
		if err != nil {
			return f, errValue
		}
		f.Value = strconv.FormatInt(v, 10)
	case "float":
		v, err := strconv.ParseFloat(strings.TrimSpace(e.Text), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return f, errValue
		}
		f.Value = strconv.FormatFloat(v, 'g', -1, 64)
	case "boolean":
		switch strings.ToLower(strings.TrimSpace(e.Text)) {
		case "true", "1":
			f.Value = "true"
		default:
			f.Value = "false"
		}
	case "datetime":
		t, err := parseTime(e.Text)
		if err != nil {
			return f, errValue
		}
		f.Value = t.Format(time.RFC3339Nano)
	}
	return f, nil
}

var timeLayouts = []string{
	time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999", "2006-01-02T15:04Z07:00", "2006-01-02T15:04", "2006-01-02",
}

// parseTime accepts ISO 8601 forms; times without a zone are UTC, and
// precision is cut to milliseconds as MongoDB stored them.
func parseTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Truncate(time.Millisecond), nil
		}
	}
	return time.Time{}, errValue
}

// formatValue is a field's response text.
func formatValue(f storage.SakeField) string {
	switch f.Type {
	case "float":
		v, _ := strconv.ParseFloat(f.Value, 64)
		return PyFloat(v)
	case "datetime":
		t, err := time.Parse(time.RFC3339Nano, f.Value)
		if err != nil {
			return f.Value
		}
		return FormatTime(t)
	}
	return f.Value
}

// FormatTime writes xsd:dateTime in UTC with fractional seconds only when set.
func FormatTime(t time.Time) string {
	t = t.UTC()
	if t.Nanosecond() == 0 {
		return t.Format("2006-01-02T15:04:05Z")
	}
	return t.Format("2006-01-02T15:04:05.000Z")
}

// PyFloat formats like Python's repr(float): shortest round trip, with ".0"
// on integral values and exponent form below 1e-4 or from 1e16.
func PyFloat(v float64) string {
	switch {
	case math.IsNaN(v):
		return "nan"
	case math.IsInf(v, 1):
		return "inf"
	case math.IsInf(v, -1):
		return "-inf"
	}
	e := strconv.FormatFloat(v, 'e', -1, 64)
	mant, expText, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(expText)
	if exp < -4 || exp >= 16 {
		sign := "+"
		if exp < 0 {
			sign, exp = "-", -exp
		}
		return mant + "e" + sign + strconv.Itoa(exp/10) + strconv.Itoa(exp%10)
	}
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if !strings.ContainsAny(s, ".") {
		s += ".0"
	}
	return s
}
