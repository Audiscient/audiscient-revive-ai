//go:build !python_toml

package main

import (
	"encoding/json"
	"errors"
	"github.com/pelletier/go-toml/v2"
	"reflect"
	"time"
)

func fullTOML(b []byte) (r tomlResult) {
	defer func() {
		if recover() != nil {
			r = tomlResult{State: "unavailable", Reason: "native parser resource or internal error"}
		}
	}()
	var data map[string]interface{}
	if e := toml.Unmarshal(b, &data); e != nil {
		r = tomlResult{State: "invalid", Reason: "invalid TOML syntax"}
		var de *toml.DecodeError
		if errors.As(e, &de) {
			r.Line, r.Column = de.Position()
		}
		return
	}
	r = tomlResult{State: "valid", Shape: map[string]string{}}
	var visit func(reflect.Value, []interface{})
	visit = func(v reflect.Value, p []interface{}) {
		if v.Kind() == reflect.Interface {
			v = v.Elem()
		}
		typ := ""
		switch v.Kind() {
		case reflect.Map:
			typ = "table"
		case reflect.Array, reflect.Slice:
			typ = "array"
		case reflect.String:
			typ = "string"
		case reflect.Bool:
			typ = "bool"
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			typ = "integer"
		case reflect.Float32, reflect.Float64:
			typ = "float"
		case reflect.Struct:
			switch v.Interface().(type) {
			case time.Time, toml.LocalDateTime:
				typ = "datetime"
			case toml.LocalDate:
				typ = "date"
			case toml.LocalTime:
				typ = "time"
			default:
				panic("unsupported type")
			}
		default:
			panic("unsupported type")
		}
		if len(p) > 0 {
			key, _ := json.Marshal(p)
			r.Shape[string(key)] = typ
		}
		if v.Kind() == reflect.Map {
			it := v.MapRange()
			for it.Next() {
				visit(it.Value(), append(p, it.Key().String()))
			}
		}
		if v.Kind() == reflect.Array || v.Kind() == reflect.Slice {
			for i := 0; i < v.Len(); i++ {
				visit(v.Index(i), append(p, i))
			}
		}
	}
	visit(reflect.ValueOf(data), nil)
	return
}
