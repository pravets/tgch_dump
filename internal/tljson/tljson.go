// Package tljson converts gotd TL objects to raw JSON preserving the TL schema:
// @type is the TL type name, fields use snake_case schema names, flags-backed
// absent optional fields are omitted.
package tljson

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tdp"
)

type typeInfoer interface{ TypeInfo() tdp.Type }

var (
	int128Type = reflect.TypeOf(bin.Int128{})
	int256Type = reflect.TypeOf(bin.Int256{})
)

func Marshal(obj any) ([]byte, error) {
	return json.Marshal(convert(reflect.ValueOf(obj)))
}

func convert(v reflect.Value) any {
	if !v.IsValid() {
		return nil
	}
	for v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		if ti, ok := v.Interface().(typeInfoer); ok {
			return convertTyped(v, ti.TypeInfo())
		}
		return convert(v.Elem())
	}
	if ti, ok := v.Interface().(typeInfoer); ok {
		return convertTyped(v, ti.TypeInfo())
	}
	if v.Kind() == reflect.Struct {
		pv := v
		if !pv.CanAddr() {
			p := reflect.New(v.Type())
			p.Elem().Set(v)
			pv = p
		} else {
			pv = pv.Addr()
		}
		if ti, ok := pv.Interface().(typeInfoer); ok {
			return convertTyped(pv, ti.TypeInfo())
		}
	}
	switch v.Kind() {
	case reflect.Struct:
		out := map[string]any{}
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			out[f.Name] = convert(v.Field(i))
		}
		return out
	case reflect.Slice, reflect.Array:
		if v.Type() == int128Type || v.Type() == int256Type {
			return hex.EncodeToString(v.Bytes())
		}
		if v.Kind() == reflect.Slice && v.IsNil() {
			return nil
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return base64.StdEncoding.EncodeToString(v.Bytes())
		}
		out := make([]any, v.Len())
		for i := 0; i < v.Len(); i++ {
			out[i] = convert(v.Index(i))
		}
		return out
	case reflect.String:
		return v.String()
	case reflect.Bool:
		return v.Bool()
	case reflect.Int64, reflect.Uint64:
		if v.CanInt() {
			return strconv.FormatInt(v.Int(), 10)
		}
		return strconv.FormatUint(v.Uint(), 10)
	case reflect.Int, reflect.Int32, reflect.Int16, reflect.Int8:
		return v.Int()
	case reflect.Uint, reflect.Uint32, reflect.Uint16, reflect.Uint8:
		return v.Uint()
	case reflect.Float32, reflect.Float64:
		return v.Float()
	default:
		if b, ok := v.Interface().(interface{ Bytes() []byte }); ok {
			return hex.EncodeToString(b.Bytes())
		}
		return fmt.Sprint(v.Interface())
	}
}

func convertTyped(v reflect.Value, typ tdp.Type) any {
	if typ.Null {
		return nil
	}
	out := map[string]any{"@type": typ.Name}
	sv := v
	if sv.Kind() == reflect.Pointer {
		if sv.IsNil() {
			return nil
		}
		sv = sv.Elem()
	}
	for i, f := range typ.Fields {
		if i == 0 && f.SchemaName == "flags" {
			continue
		}
		fv := sv.FieldByName(f.Name)
		if !fv.IsValid() {
			continue
		}
		if f.Null && fv.IsZero() {
			continue
		}
		out[f.SchemaName] = convert(fv)
	}
	return out
}
