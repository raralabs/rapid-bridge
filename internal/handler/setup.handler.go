package handler

import (
	"net/http"
	"rapid-bridge/constants"
	"rapid-bridge/domain/port"
	errors "rapid-bridge/internal/error"
	"rapid-bridge/internal/service"

	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
)

type SetupHandler struct {
	logger port.Logger
}

func NewSetupHandler(logger port.Logger) *SetupHandler {
	return &SetupHandler{logger: logger}
}

// HandleSetup reports the banks and applications set up in this bridge.
func (h *SetupHandler) HandleSetup(c echo.Context) error {
	report, err := service.ReadSetup(constants.RapidBridgeData)
	if err != nil {
		h.logger.Error("Failed to read setup", zap.String("error", err.Error()))
		return errors.NewRapidLinksError("Failed to read setup: "+err.Error(), 500)
	}
	return c.JSON(http.StatusOK, report)
}
