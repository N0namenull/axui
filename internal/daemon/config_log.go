package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"

	"github.com/n0namenull/axui/internal/compile"
	"github.com/n0namenull/axui/internal/geoip"
	"github.com/n0namenull/axui/internal/netfilter"
)

// configStageError carries an explicit safe stage or reason alongside the
// original error returned to the caller. Never log the original as a fallback.
type configStageError struct {
	reason string
	cause  error
}

func (e *configStageError) Error() string {
	if e.cause == nil {
		return e.reason
	}
	return e.cause.Error()
}

// ErrEngineApply identifies failures while sing-box constructs and starts the
// compiled configuration. Callers without the panel token receive a safe
// summary instead of errors that may include profile-provided paths.
var ErrEngineApply = errors.New("sing-box could not apply the configuration")

func (e *configStageError) Is(target error) bool {
	return target == ErrEngineApply && e.reason == "sing-box apply"
}

func (e *configStageError) Unwrap() error { return e.cause }

func atConfigStage(err error, reason string) error {
	if err == nil {
		return nil
	}
	return &configStageError{reason: reason, cause: err}
}

// savedRecoveryActivationError reports the durable save without disclosing
// raw address-book paths or I/O errors to either the API or audit log.
type savedRecoveryActivationError struct{ cause error }

func (e *savedRecoveryActivationError) Error() string {
	return "saved configuration, but activation failed; interception remains inactive: " + configFailureReason(e.cause)
}

func (e *savedRecoveryActivationError) Unwrap() error { return e.cause }

func configFailureReason(err error) string {
	// A diagnostic can include a joined error. Keep it in one log record.
	reason := describeConfigFailure(err)
	return strings.ReplaceAll(strings.ReplaceAll(reason, "\r", `\r`), "\n", `\n`)
}

// Route errors may contain interface names and netlink details. Retain the
// underlying error for the API, but expose only a fixed category to logs.
func routeFailureReason(err error) string {
	switch {
	case errors.Is(err, syscall.EEXIST):
		return "conflicting policy route"
	case errors.Is(err, syscall.EPERM), errors.Is(err, syscall.EACCES):
		return "permission denied"
	case errors.Is(err, syscall.ENODEV):
		return "interface unavailable"
	default:
		return errPolicyRouteAcquisition.Error()
	}
}

func describeConfigFailure(err error) string {
	var staged *configStageError
	var savedFailure *savedRecoveryActivationError
	reason := "apply interception configuration"
	switch {
	case errors.Is(err, ErrEngineApply):
		return ErrEngineApply.Error()
	case errors.As(err, &savedFailure):
		return savedFailure.Error()
	case errors.Is(err, compile.ErrIngressRuleBudget):
		return compile.ErrIngressRuleBudget.Error()
	case errors.Is(err, compile.ErrOpenWrtScopeTopology):
		return compile.ErrOpenWrtScopeTopology.Error()
	case errors.Is(err, compile.ErrSubscriptionProfile):
		return compile.ErrSubscriptionProfile.Error()
	case errors.Is(err, geoip.ErrTooManyNetworks):
		return geoip.ErrTooManyNetworks.Error()
	case errors.Is(err, geoip.ErrDatabaseTooLarge):
		return geoip.ErrDatabaseTooLarge.Error()
	case errors.Is(err, geoip.ErrInvalidTree):
		return geoip.ErrInvalidTree.Error()
	case compile.RejectedSavedConnection(err) != nil:
		return compile.RejectedSavedConnection(err).Error()
	case errors.Is(err, errPolicyRouteAcquisition):
		return routeFailureReason(err)
	case errors.As(err, &staged):
		reason = staged.reason
	case errors.Is(err, errProtectionPreflight):
		reason = errProtectionPreflight.Error()
	case errors.Is(err, errInstallInterception):
		reason = errInstallInterception.Error()
	}
	var restore *netfilter.RestoreFailure
	if errors.As(err, &restore) {
		if restore.Line > 0 {
			return fmt.Sprintf("%s: iptables-restore failed at line %d (exit %d)", reason, restore.Line, restore.ExitCode)
		}
		if restore.ExitCode >= 0 {
			return fmt.Sprintf("%s: iptables-restore failed (exit %d)", reason, restore.ExitCode)
		}
		return reason + ": iptables-restore failed"
	}
	var jump *netfilter.JumpInsertFailure
	if errors.As(err, &jump) {
		if jump.ExitCode >= 0 {
			return fmt.Sprintf("%s: could not insert firewall jump (%s, exit %d)", reason, jump.Reason, jump.ExitCode)
		}
		return fmt.Sprintf("%s: could not insert firewall jump (%s)", reason, jump.Reason)
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return reason + ": timed out"
	case errors.Is(err, context.Canceled):
		return reason + ": canceled"
	case errors.Is(err, syscall.EADDRINUSE):
		return reason + ": address already in use"
	case errors.Is(err, syscall.EADDRNOTAVAIL):
		return reason + ": address not available"
	}
	return reason
}
