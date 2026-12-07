package view

import (
	"bytes"
	"errors"
	"reflect"
)

const (
	maxViewValues = 600000
	maxViewText   = 16 << 20
	maxViewHTML   = 16 << 20
)

var errViewBudget = errors.New("run data exceeds the HTML report budget")

// CheckBudget bounds the evidence before the CLI copies paths and formats
// notes, and before Render expands the page model. Walk the exported fields
// so nested diagnostic collections count without serializing them again.
func CheckBudget(in Input) error {
	values, text := maxViewValues, maxViewText
	var visit func(reflect.Value) bool
	visit = func(value reflect.Value) bool {
		values--
		if values < 0 {
			return false
		}
		switch value.Kind() {
		case reflect.Pointer:
			return value.IsNil() || visit(value.Elem())
		case reflect.String:
			text -= value.Len()
			return text >= 0
		case reflect.Slice:
			for i := 0; i < value.Len(); i++ {
				if !visit(value.Index(i)) {
					return false
				}
			}
		case reflect.Struct:
			for i := 0; i < value.NumField(); i++ {
				if value.Type().Field(i).IsExported() && !visit(value.Field(i)) {
					return false
				}
			}
		case reflect.Map:
			each := value.MapRange()
			for each.Next() {
				if !visit(each.Key()) || !visit(each.Value()) {
					return false
				}
			}
		}
		return true
	}
	if !visit(reflect.ValueOf(in)) {
		return errViewBudget
	}
	return nil
}

type pageBuffer struct{ bytes.Buffer }

func (out *pageBuffer) Write(p []byte) (int, error) {
	if len(p) > maxViewHTML-out.Len() {
		return 0, errViewBudget
	}
	return out.Buffer.Write(p)
}

func (out *pageBuffer) WriteString(s string) (int, error) {
	if len(s) > maxViewHTML-out.Len() {
		return 0, errViewBudget
	}
	return out.Buffer.WriteString(s)
}
