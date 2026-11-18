// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !darwin

package platform

// CheckUSBAccess: only Linux needs a rule today.
func CheckUSBAccess() USBAccess { return USBAccess{OK: true} }

// InstallUSBRule is Linux-only.
func InstallUSBRule() error { return ErrUnsupported }

// InstallUSBRuleWithPrompt is Linux-only.
func InstallUSBRuleWithPrompt() error { return ErrUnsupported }

// ManualAccessSteps: nothing to do outside Linux today.
func ManualAccessSteps() string { return "" }

// RemoveUSBRule is Linux-only.
func RemoveUSBRule() error { return ErrUnsupported }

// RemoveUSBRuleWithPrompt is Linux-only (nothing to remove elsewhere).
func RemoveUSBRuleWithPrompt() error { return nil }

// USBRuleInstalled: there is no rule outside Linux.
func USBRuleInstalled() bool { return false }

// CanAskForRoot: elsewhere the app itself runs elevated (Windows).
func CanAskForRoot() bool { return false }

// RemoveAccessSteps: nothing to undo outside Linux.
func RemoveAccessSteps() string { return "" }

// UdevRulePath: there is no rule outside Linux.
var UdevRulePath = ""
