package orchestrator

import (
	"context"
	"fmt"

	"brother-d600-updater/internal/ptouch"
	"brother-d600-updater/internal/transfer"
	"brother-d600-updater/internal/updates"
)

type Device interface {
	transfer.Transport
	Initialize(context.Context) error
	Status(context.Context) (ptouch.Status, error)
	Inventory(context.Context) (ptouch.FileList, error)
	ChangeMode(context.Context) error
	Restart(context.Context) error
	Reconnect(context.Context) error
}

type FinalizeDevice interface {
	Connect(context.Context) error
	Status(context.Context) (ptouch.Status, error)
	Inventory(context.Context) (ptouch.FileList, error)
	ChangeMode(context.Context) error
	Restart(context.Context) error
	Reconnect(context.Context) error
}

type Report struct {
	Plan      updates.Plan      `json:"plan"`
	Transfers []transfer.Result `json:"transfers"`
	Restarted bool              `json:"restarted"`
	Verified  bool              `json:"verified"`
}

type FinalizationReport struct {
	Components []string `json:"components"`
	Restarted  bool     `json:"restarted"`
	Verified   bool     `json:"verified"`
}

func Finalize(ctx context.Context, device FinalizeDevice, updatePackage updates.Package) (FinalizationReport, error) {
	report := FinalizationReport{}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	expectedByTarget := make(map[string]updates.Image)
	for _, archive := range updatePackage.PDZ {
		for _, image := range archive.Images {
			if _, exists := expectedByTarget[image.TargetCode]; exists {
				return report, fmt.Errorf("package contains duplicate target code %s", image.TargetCode)
			}
			expectedByTarget[image.TargetCode] = image
			report.Components = append(report.Components, image.Component)
		}
	}
	if len(expectedByTarget) == 0 {
		return report, fmt.Errorf("package contains no firmware images")
	}
	if err := device.Connect(ctx); err != nil {
		return report, fmt.Errorf("connect to completed transfer: %w", err)
	}
	if err := device.ChangeMode(ctx); err != nil {
		return report, fmt.Errorf("change printer mode: %w", err)
	}
	if err := device.Restart(ctx); err != nil {
		return report, fmt.Errorf("restart printer: %w", err)
	}
	report.Restarted = true
	if err := device.Reconnect(ctx); err != nil {
		return report, fmt.Errorf("reconnect after restart: %w", err)
	}
	status, err := device.Status(ctx)
	if err != nil {
		return report, fmt.Errorf("read post-update status: %w", err)
	}
	if err := validateDeviceStatus(status); err != nil {
		return report, fmt.Errorf("validate post-update status: %w", err)
	}
	inventory, err := device.Inventory(ctx)
	if err != nil {
		return report, fmt.Errorf("read post-update inventory: %w", err)
	}
	installedByTarget := make(map[string]string)
	for _, record := range inventory.Records {
		if record.Descriptor != nil {
			installedByTarget[record.Descriptor.TargetCode] = record.Descriptor.HeaderSHA256
		}
	}
	for target, image := range expectedByTarget {
		if installedByTarget[target] != image.HeaderSHA256 {
			return report, fmt.Errorf("post-update descriptor for %s does not match the package", image.Component)
		}
	}
	report.Verified = true
	return report, nil
}

func Run(ctx context.Context, device Device, updatePackage updates.Package, progress func(transfer.Progress)) (Report, error) {
	report := Report{}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if err := device.Initialize(ctx); err != nil {
		return report, fmt.Errorf("initialize transfer protocol: %w", err)
	}
	status, err := device.Status(ctx)
	if err != nil {
		return report, fmt.Errorf("read pre-update status: %w", err)
	}
	if err := validateDeviceStatus(status); err != nil {
		return report, fmt.Errorf("validate pre-update status: %w", err)
	}
	inventory, err := device.Inventory(ctx)
	if err != nil {
		return report, fmt.Errorf("read pre-update inventory: %w", err)
	}
	report.Plan, err = updates.BuildPlan(updatePackage, inventory)
	if err != nil {
		return report, fmt.Errorf("build update plan: %w", err)
	}

	imagesByTarget := make(map[string]updates.Image)
	for _, archive := range updatePackage.PDZ {
		for _, image := range archive.Images {
			if _, exists := imagesByTarget[image.TargetCode]; exists {
				return report, fmt.Errorf("package contains duplicate target code %s", image.TargetCode)
			}
			imagesByTarget[image.TargetCode] = image
		}
	}
	updatesRequired := 0
	for _, action := range report.Plan.Actions {
		switch action.Decision {
		case "update":
			updatesRequired++
		case "current", "skip_downgrade":
		default:
			return report, fmt.Errorf("component %s has non-actionable decision %q: %s", action.Component, action.Decision, action.Reason)
		}
	}
	if updatesRequired == 0 {
		report.Verified = true
		return report, nil
	}

	for _, action := range report.Plan.Actions {
		if action.Decision != "update" {
			continue
		}
		image, exists := imagesByTarget[action.TargetCode]
		if !exists {
			return report, fmt.Errorf("planned target %s has no loaded image", action.TargetCode)
		}
		result, err := transfer.Send(ctx, device, image.Descriptor, image.Payload, progress)
		report.Transfers = append(report.Transfers, result)
		if err != nil {
			return report, fmt.Errorf("transfer %s: %w", action.Component, err)
		}
	}

	if err := device.ChangeMode(ctx); err != nil {
		return report, fmt.Errorf("change printer mode: %w", err)
	}
	if err := device.Restart(ctx); err != nil {
		return report, fmt.Errorf("restart printer: %w", err)
	}
	report.Restarted = true
	if err := device.Reconnect(ctx); err != nil {
		return report, fmt.Errorf("reconnect after restart: %w", err)
	}
	status, err = device.Status(ctx)
	if err != nil {
		return report, fmt.Errorf("read post-update status: %w", err)
	}
	if err := validateDeviceStatus(status); err != nil {
		return report, fmt.Errorf("validate post-update status: %w", err)
	}
	postInventory, err := device.Inventory(ctx)
	if err != nil {
		return report, fmt.Errorf("read post-update inventory: %w", err)
	}
	installedByTarget := make(map[string]string)
	for _, record := range postInventory.Records {
		if record.Descriptor != nil {
			installedByTarget[record.Descriptor.TargetCode] = record.Descriptor.HeaderSHA256
		}
	}
	for _, action := range report.Plan.Actions {
		if action.Decision != "update" {
			continue
		}
		image := imagesByTarget[action.TargetCode]
		if installedByTarget[action.TargetCode] != image.HeaderSHA256 {
			return report, fmt.Errorf("post-update descriptor for %s does not match the package", action.Component)
		}
	}
	report.Verified = true
	return report, nil
}

func validateDeviceStatus(status ptouch.Status) error {
	if !status.HeaderValid {
		return fmt.Errorf("invalid Brother status header")
	}
	if !status.PTD600Identity {
		return fmt.Errorf("device identity %s is not PT-D600", status.DeviceIdentity)
	}
	return nil
}
