package util

import (
	"reflect"
	"strings"
	"time"

	"github.com/go-playground/validator/v10"
)

type CustomValidator struct {
	Validator *validator.Validate
}

func NewCustomValidator() *CustomValidator {
	validate := validator.New()

	validate.RegisterValidation("date", validateDate)
	validate.RegisterValidation("slug", validateSlug)

	validate.RegisterTagNameFunc(func(fld reflect.StructField) string {
		name := strings.SplitN(fld.Tag.Get("json"), ",", 2)[0]
		if name == "-" {
			return ""
		}
		return name
	})

	return &CustomValidator{
		Validator: validate,
	}
}

func validateSlug(fl validator.FieldLevel) bool {
	return IsValidSlug(fl.Field().String())
}

// IsValidSlug reports whether s can be used as a single directory name
// when building key file paths.
func IsValidSlug(s string) bool {
	if s == "" || s == "." || s == ".." {
		return false
	}
	return !strings.ContainsAny(s, "/\\\x00")
}

func validateDate(fl validator.FieldLevel) bool {
	date := fl.Field().String()
	_, err := time.Parse(time.DateOnly, date)
	return err == nil
}

func (cv *CustomValidator) Validate(i interface{}) error {
	return cv.Validator.Struct(i)
}
