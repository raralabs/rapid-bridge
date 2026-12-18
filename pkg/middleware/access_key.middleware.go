package middleware

import (
	"crypto/subtle"
	"net/http"
	"rapid-bridge/constants"

	"github.com/labstack/echo/v4"
)

// AccessKeyMiddleware rejects requests that don't carry key in the
// X-Bridge-Access-Key header. It is used in local mode (BRIDGE_ACCESS_KEY set)
// so that only programs given the key can use the bridge.
func AccessKeyMiddleware(key string) echo.MiddlewareFunc {
	want := []byte(key)
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			got := []byte(c.Request().Header.Get(constants.AccessKeyHeader))
			if subtle.ConstantTimeCompare(got, want) != 1 {
				return c.JSON(http.StatusUnauthorized, map[string]interface{}{
					"message": constants.AccessKeyHeader + " is missing or wrong",
					"code":    http.StatusUnauthorized,
				})
			}
			return next(c)
		}
	}
}
