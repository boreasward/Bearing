package db

import (
	"errors"
	"reflect"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Guard fails, before it is sent, a statement with a text parameter UTF-8 cannot carry (a lone surrogate), with what
// psycopg says of it; the statements of this repository are all written out, so their parameters are known by then.
// A statement read with gorm's Row() cannot fail this way (Row returns nil): one that takes a caller's text uses Rows.
func Guard(conn *gorm.DB) error {
	const name = "ia:encodable"
	callbacks := conn.Callback()
	return errors.Join(
		callbacks.Raw().Before("gorm:raw").Register(name, encodable),
		callbacks.Row().Before("gorm:row").Register(name, encodable),
		callbacks.Query().Before("gorm:query").Register(name, encodable),
	)
}

func encodable(statement *gorm.DB) {
	for _, parameter := range statement.Statement.Vars {
		if err := encodableValue(reflect.ValueOf(parameter)); err != nil {
			_ = statement.AddError(err)
			return
		}
	}
}

// encodableValue looks at the texts a parameter is made of: a string, bytes (jsonb), a list of strings, or a pointer to
// one of these.
func encodableValue(value reflect.Value) error {
	switch value.Kind() {
	case reflect.Pointer, reflect.Interface:
		return encodableValue(value.Elem())
	case reflect.String:
		return pyapi.Encodable(value.String())
	case reflect.Slice:
		if value.Type().Elem().Kind() == reflect.Uint8 {
			return pyapi.Encodable(string(value.Bytes()))
		}
		for i := range value.Len() {
			if err := encodableValue(value.Index(i)); err != nil {
				return err
			}
		}
	}
	return nil
}
