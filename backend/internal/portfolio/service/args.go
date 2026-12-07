package service

// The argument checks of toolsurface.validation, over the JSON values of a request body. A parameter the body does not
// have takes the function's default.

import (
	"encoding/json"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

func badArgument(message string) error { return refused("invalid_argument: " + message) }

// stringArg is a value that is a JSON string; ok is false for anything else.
func stringArg(body pyapi.Object, name string) (string, bool) {
	value, ok := body.Decoded(name).(string)
	return value, ok
}

// textArg is a non-empty string.
func textArg(body pyapi.Object, name string) (string, error) {
	value, ok := stringArg(body, name)
	if !ok || value == "" {
		return "", badArgument(name + " 必须是非空字符串")
	}
	return value, nil
}

// noteArg is an optional string, "" when absent.
func noteArg(body pyapi.Object, name string) (string, error) {
	if !body.Has(name) {
		return "", nil
	}
	value, ok := stringArg(body, name)
	if !ok {
		return "", badArgument("note 必须是字符串")
	}
	return value, nil
}

func confirmedArg(body pyapi.Object) (bool, error) {
	value, ok := body.Decoded("confirmed").(bool)
	if !ok {
		return false, badArgument("confirmed 必须是布尔值")
	}
	return value, nil
}

// decimalArg is Decimal(str(value)) of a JSON number; true and false are not numbers.
func decimalArg(body pyapi.Object, name string) (decimal.Decimal, error) {
	number, ok := body.Decoded(name).(json.Number)
	if ok {
		if value, err := basis.FromJSONNumber(number.String()); err == nil {
			return value, nil
		}
	}
	return decimal.Decimal{}, badArgument(name + " 必须是数字")
}

// positiveArg is number_arg.
func positiveArg(body pyapi.Object, name string) (decimal.Decimal, error) {
	value, err := decimalArg(body, name)
	if err == nil && value.Sign() <= 0 {
		err = badArgument(name + " 必须大于零")
	}
	return value, err
}

// nonZeroArg is signed_number_arg.
func nonZeroArg(body pyapi.Object, name string) (decimal.Decimal, error) {
	value, err := decimalArg(body, name)
	if err == nil && value.Sign() == 0 {
		err = badArgument(name + " 不能为零")
	}
	return value, err
}

// instantArg is datetime_arg: an ISO time with a zone.
func instantArg(body pyapi.Object, name string) (time.Time, error) {
	text, _ := stringArg(body, name)
	value, aware, ok := ParseDatetime(text)
	if !ok {
		return time.Time{}, badArgument(name + " 必须是 ISO 时间")
	}
	if !aware {
		return time.Time{}, badArgument(name + " 需带时区")
	}
	return value, nil
}

// dateArg is date_arg.
func dateArg(body pyapi.Object, name string) (basis.Date, error) {
	text, _ := stringArg(body, name)
	value, ok := ParseDate(text)
	if !ok {
		return basis.Date{}, badArgument(name + " 必须是 YYYY-MM-DD")
	}
	return basis.DateOf(value), nil
}
