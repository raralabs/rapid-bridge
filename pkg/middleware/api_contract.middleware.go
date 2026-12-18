package middleware

import (
	"fmt"
	"net/http"
	"rapid-bridge/constants"
	"rapid-bridge/pkg/util"

	"github.com/labstack/echo/v4"
)

func APIContractMiddleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			reqCtx := util.GetReqCtxFromEchoCtx(c)

			for _, header := range []string{constants.From, constants.To, constants.KeyVersion} {
				value, _ := reqCtx.Value(header).(string)
				if value == "" {
					return echo.NewHTTPError(http.StatusBadRequest, fmt.Sprintf("%s not found in header", header))
				}
				// These values become file paths; refuse anything that could
				// leave the data folder.
				if !util.ValidSlug(value) {
					return echo.NewHTTPError(http.StatusBadRequest, fmt.Sprintf("%s is not valid: use letters, digits, '.', '_' and '-' only", header))
				}
			}

			return next(c)
		}
	}
}
