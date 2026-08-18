package updates

import (
	"fmt"
	"strconv"

	"brother-d600-updater/internal/pd3"
	"brother-d600-updater/internal/ptouch"
)

type Plan struct {
	PackagePath string   `json:"package_path"`
	Actions     []Action `json:"actions"`
}

type Action struct {
	Component        string `json:"component"`
	TargetCode       string `json:"target_code"`
	InstalledVersion string `json:"installed_version,omitempty"`
	PackageVersion   string `json:"package_version"`
	Decision         string `json:"decision"`
	Reason           string `json:"reason"`
}

func BuildPlan(updatePackage Package, inventory ptouch.FileList) (Plan, error) {
	installedByTarget := make(map[string]pd3.Header)
	for _, record := range inventory.Records {
		if record.Descriptor == nil {
			continue
		}
		if _, exists := installedByTarget[record.Descriptor.TargetCode]; exists {
			return Plan{}, fmt.Errorf("inventory contains duplicate target code %s", record.Descriptor.TargetCode)
		}
		installedByTarget[record.Descriptor.TargetCode] = *record.Descriptor
	}

	plan := Plan{PackagePath: updatePackage.Path}
	for _, archive := range updatePackage.PDZ {
		for _, image := range archive.Images {
			action := Action{
				Component:      image.Component,
				TargetCode:     image.TargetCode,
				PackageVersion: image.Version,
			}
			if !image.PTD600Compatible {
				action.Decision = "blocked"
				action.Reason = "package device identity is not PT-D600"
				plan.Actions = append(plan.Actions, action)
				continue
			}

			installed, exists := installedByTarget[image.TargetCode]
			if !exists {
				action.Decision = "install"
				action.Reason = "target component is not present in the inventory"
				plan.Actions = append(plan.Actions, action)
				continue
			}
			action.InstalledVersion = installed.Version
			if !installed.PTD600Compatible || installed.DeviceIdentity != image.DeviceIdentity {
				action.Decision = "blocked"
				action.Reason = "installed and package device identities differ"
				plan.Actions = append(plan.Actions, action)
				continue
			}
			if installed.Component != image.Component {
				action.Decision = "blocked"
				action.Reason = fmt.Sprintf("target code belongs to installed component %s", installed.Component)
				plan.Actions = append(plan.Actions, action)
				continue
			}

			installedNumber, installedSuffix, err := parseVersion(installed.Version)
			if err != nil {
				return Plan{}, fmt.Errorf("parse installed %s version: %w", installed.Component, err)
			}
			packageNumber, packageSuffix, err := parseVersion(image.Version)
			if err != nil {
				return Plan{}, fmt.Errorf("parse package %s version: %w", image.Component, err)
			}
			if installedSuffix != packageSuffix {
				action.Decision = "blocked"
				action.Reason = fmt.Sprintf("version regions differ: installed %s, package %s", installedSuffix, packageSuffix)
			} else if packageNumber > installedNumber {
				action.Decision = "update"
				action.Reason = "package version is newer"
			} else if packageNumber < installedNumber {
				action.Decision = "skip_downgrade"
				action.Reason = "package version is older"
			} else if installed.HeaderSHA256 != "" && installed.HeaderSHA256 == image.HeaderSHA256 {
				action.Decision = "current"
				action.Reason = "version and complete descriptor header match"
			} else {
				action.Decision = "review"
				action.Reason = "version matches but descriptor metadata differs"
			}
			plan.Actions = append(plan.Actions, action)
		}
	}
	return plan, nil
}

func parseVersion(version string) (int, string, error) {
	if len(version) < 5 || version[0] != 'V' {
		return 0, "", fmt.Errorf("unsupported version %q", version)
	}
	number, err := strconv.Atoi(version[1:5])
	if err != nil {
		return 0, "", fmt.Errorf("unsupported version %q: %w", version, err)
	}
	return number, version[5:], nil
}
