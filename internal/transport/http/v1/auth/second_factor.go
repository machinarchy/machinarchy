package auth

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
	"github.com/machinarchy/machinarchy/internal/transport/http/jsonbody"
)

// SecondFactorRequest proves who is asking: the password and, for an account
// that has a second factor, a code of the app or a recovery code.
type SecondFactorRequest struct {
	Password string `json:"password" binding:"required" example:"account-password"`
	Code     string `json:"code,omitempty" example:"123456"`
}

// SecondFactorConfirmRequest is the first code of the new key.
type SecondFactorConfirmRequest struct {
	Code string `json:"code" binding:"required" example:"123456"`
}

// SecondFactorSetupResponse is a new key. It is shown once.
type SecondFactorSetupResponse struct {
	// Key is the key as text, for an app that cannot read a QR code.
	Key string `json:"key"`
	// URI is what the QR code holds (otpauth).
	URI string `json:"uri"`
	// ExpiresAt is until when the setup can be confirmed.
	ExpiresAt time.Time `json:"expiresAt"`
}

// RecoveryCodesResponse holds the recovery codes. They are shown once.
type RecoveryCodesResponse struct {
	RecoveryCodes []string `json:"recoveryCodes"`
}

// GetSecondFactor says whether the caller has a second factor.
// @Summary Get my second factor
// @Description Whether the caller has a second factor, since when, and how many recovery codes are left. Never the key or a code. Needs a login session (API tokens are refused).
// @Tags Authentication
// @Produce json
// @Security BearerAuth
// @Success 200 {object} domain.SecondFactorState
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/me/second-factor [get]
func (h *Handler) GetSecondFactor(c echo.Context) error {
	state, err := h.authService.SecondFactor(c.Request().Context(), principalOf(c))
	if err != nil {
		return respondSecondFactor(c, err)
	}
	return c.JSON(http.StatusOK, state)
}

// StartSecondFactor makes a new key.
// @Summary Set up my second factor
// @Description Makes a new key for an authenticator app (RFC 6238, 6 digits, 30 seconds). Nothing changes until a code of it is confirmed within 10 minutes, in the same session. Replacing a second factor also needs a code of the old one or a recovery code (403 second_factor_required without it, second_factor_invalid when wrong). The key is shown once.
// @Tags Authentication
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body SecondFactorRequest true "Password, and a code to replace a second factor"
// @Success 200 {object} SecondFactorSetupResponse
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/me/second-factor [post]
func (h *Handler) StartSecondFactor(c echo.Context) error {
	var req SecondFactorRequest
	if err := jsonbody.Decode(c, &req); err != nil || req.Password == "" {
		return jsonbody.Write(c, err, "password is required")
	}
	setup, err := h.authService.StartSecondFactor(c.Request().Context(), principalOf(c), req.Password, req.Code)
	if err != nil {
		return respondSecondFactor(c, err)
	}
	return c.JSON(http.StatusOK, SecondFactorSetupResponse{Key: setup.Key, URI: setup.URI, ExpiresAt: setup.ExpiresAt})
}

// ConfirmSecondFactor turns the new key into the caller's second factor.
// @Summary Confirm my second factor
// @Description Takes the first code of the new key, turns the second factor on and ends the caller's other sessions. Returns 10 recovery codes, shown once; earlier ones stop working. 409 when no setup of this session waits.
// @Tags Authentication
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body SecondFactorConfirmRequest true "The code the app shows"
// @Success 200 {object} RecoveryCodesResponse
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/me/second-factor/confirm [post]
func (h *Handler) ConfirmSecondFactor(c echo.Context) error {
	var req SecondFactorConfirmRequest
	if err := jsonbody.Decode(c, &req); err != nil || req.Code == "" {
		return jsonbody.Write(c, err, "code is required")
	}
	codes, err := h.authService.ConfirmSecondFactor(c.Request().Context(), principalOf(c), req.Code)
	if err != nil {
		return respondSecondFactor(c, err)
	}
	return c.JSON(http.StatusOK, RecoveryCodesResponse{RecoveryCodes: codes})
}

// RemoveSecondFactor turns the caller's second factor off.
// @Summary Remove my second factor
// @Description Needs the password and a code of the app or a recovery code. The password alone signs in afterwards.
// @Tags Authentication
// @Accept json
// @Security BearerAuth
// @Param request body SecondFactorRequest true "Password and code"
// @Success 204 "Removed"
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/me/second-factor/remove [post]
func (h *Handler) RemoveSecondFactor(c echo.Context) error {
	var req SecondFactorRequest
	if err := jsonbody.Decode(c, &req); err != nil || req.Password == "" {
		return jsonbody.Write(c, err, "password is required")
	}
	if err := h.authService.RemoveSecondFactor(c.Request().Context(), principalOf(c), req.Password, req.Code); err != nil {
		return respondSecondFactor(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// respondSignInCode writes an error of the code at sign-in: 401, as for a wrong
// password, because nobody is signed in.
func respondSignInCode(c echo.Context, err error) error {
	switch {
	case errors.Is(err, domain.ErrSecondFactorRequired):
		return httperr.Write(c, http.StatusUnauthorized, httperr.CodeSecondFactorRequired, err.Error())
	case errors.Is(err, domain.ErrWrongCode):
		return httperr.Write(c, http.StatusUnauthorized, httperr.CodeSecondFactorInvalid, err.Error())
	}
	return respondSecondFactor(c, err)
}

// respondSecondFactor writes an error of a route that takes a password or a code.
func respondSecondFactor(c echo.Context, err error) error {
	if throttled(c, err) {
		return httperr.Status(c, http.StatusTooManyRequests, err.Error())
	}
	var stopped *domain.CodesStoppedError
	if errors.As(err, &stopped) {
		c.Response().Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(stopped.RetryAfter.Seconds()))))
	}
	return httperr.FromError(c, err, secondFactorMappings...)
}

var secondFactorMappings = append([]httperr.Mapping{
	httperr.Map(domain.ErrInvalidCredentials, http.StatusForbidden, "the current password is incorrect"),
	httperr.Map(domain.ErrNoSecondFactor, http.StatusNotFound, ""),
	{Target: domain.ErrWrongCode, Status: http.StatusForbidden, Code: httperr.CodeSecondFactorInvalid},
	{Target: domain.ErrSecondFactorRequired, Status: http.StatusForbidden, Code: httperr.CodeSecondFactorRequired},
	{Target: domain.ErrSecondFactorSetupExpired, Status: http.StatusConflict, Code: httperr.CodeSecondFactorSetupExpired},
	{Target: domain.ErrCodesStopped, Status: http.StatusTooManyRequests, Code: httperr.CodeSecondFactorLocked},
}, errorMappings...)
