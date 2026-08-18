package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"brother-d600-updater/internal/orchestrator"
	"brother-d600-updater/internal/ptouch"
	"brother-d600-updater/internal/transfer"
	"brother-d600-updater/internal/updates"
	"brother-d600-updater/internal/usbfs"
)

type probeReport struct {
	Device usbfs.Device  `json:"device"`
	Status ptouch.Status `json:"status"`
}

type inventoryReport struct {
	Device    usbfs.Device    `json:"device"`
	Inventory ptouch.FileList `json:"inventory"`
}

type planReport struct {
	Device usbfs.Device `json:"device"`
	Plan   updates.Plan `json:"plan"`
}

type simulationReport struct {
	PackagePath   string                `json:"package_path"`
	PackageSHA256 string                `json:"package_sha256"`
	Images        []transfer.Simulation `json:"images"`
}

type updateReport struct {
	Device usbfs.Device        `json:"device"`
	Update orchestrator.Report `json:"update"`
}

func main() {
	serial := flag.String("serial", "", "select only the PT-D600 with this serial number")
	timeout := flag.Duration("timeout", time.Second, "USB write and read timeout")
	list := flag.Bool("list", false, "list matching devices without opening them")
	inspectPath := flag.String("inspect", "", "inspect an update ZIP without opening USB")
	inventory := flag.Bool("inventory", false, "request the read-only extended file list")
	planPath := flag.String("plan", "", "build a read-only update plan for an update ZIP")
	simulatePath := flag.String("simulate", "", "simulate all transfers in an update ZIP without opening USB")
	updatePath := flag.String("update", "", "apply an update ZIP to the selected PT-D600")
	updateConfirmation := flag.String("confirm-update", "", "confirm a live update by repeating the selected serial number")
	batchLength := flag.Int("batch-length", 64<<10, "simulated bytes requested per printer status")
	reconnectTimeout := flag.Duration("reconnect-timeout", 30*time.Second, "maximum time to wait for the printer after restart")
	flag.Parse()
	if *updatePath != "" {
		if *list || *inspectPath != "" || *inventory || *planPath != "" || *simulatePath != "" {
			fmt.Fprintln(os.Stderr, "error: -update cannot be combined with another operation")
			os.Exit(1)
		}
		if err := validateUpdateRequest(*serial, *updateConfirmation); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	} else if *updateConfirmation != "" {
		fmt.Fprintln(os.Stderr, "error: -confirm-update requires -update")
		os.Exit(1)
	}
	if *inspectPath != "" {
		updatePackage, err := updates.Inspect(*inspectPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(updatePackage); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}
	if *simulatePath != "" {
		updatePackage, err := updates.Inspect(*simulatePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		report := simulationReport{PackagePath: updatePackage.Path, PackageSHA256: updatePackage.SHA256}
		for _, archive := range updatePackage.PDZ {
			for _, image := range archive.Images {
				simulation, err := transfer.Simulate(context.Background(), image.Descriptor, image.Payload, *batchLength)
				if err != nil {
					fmt.Fprintf(os.Stderr, "error: simulate %s: %v\n", image.Name, err)
					os.Exit(1)
				}
				report.Images = append(report.Images, simulation)
			}
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(report); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}

	devices, err := usbfs.FindDevices()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if *serial != "" {
		matching := devices[:0]
		for _, device := range devices {
			if device.Serial == *serial {
				matching = append(matching, device)
			}
		}
		devices = matching
	}
	if *list {
		if err := json.NewEncoder(os.Stdout).Encode(devices); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}
	if len(devices) == 0 {
		fmt.Fprintln(os.Stderr, "error: no matching Brother PT-D600 (04f9:2074) found")
		os.Exit(1)
	}
	if len(devices) > 1 {
		fmt.Fprintln(os.Stderr, "error: multiple PT-D600 devices found; select one with -serial")
		os.Exit(1)
	}
	if *updatePath != "" {
		updatePackage, err := updates.Inspect(*updatePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		updater, err := usbfs.NewUpdater(devices[0], *timeout, *reconnectTimeout)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		defer updater.Close()
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		fmt.Fprintln(os.Stderr, "CAUTION: Keep the printer connected to power and USB until this command finishes. An interruption can cause an incomplete update.")
		result, err := orchestrator.Run(ctx, updater, updatePackage)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		report := updateReport{Device: devices[0], Update: result}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(report); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}
	if *inventory || *planPath != "" {
		count, data, err := devices[0].ReadExtendedFileList(*timeout, ptouch.MaxFileRecords)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		fileList, err := ptouch.ParseExtendedFileList(count, data)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		if *planPath != "" {
			updatePackage, err := updates.Inspect(*planPath)
			if err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
				os.Exit(1)
			}
			plan, err := updates.BuildPlan(updatePackage, fileList)
			if err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
				os.Exit(1)
			}
			report := planReport{Device: devices[0], Plan: plan}
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			if err := encoder.Encode(report); err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
				os.Exit(1)
			}
			return
		}
		report := inventoryReport{Device: devices[0], Inventory: fileList}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(report); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}

	response, err := devices[0].ReadStatus(*timeout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	status, err := ptouch.ParseStatus(response)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}

	report := probeReport{Device: devices[0], Status: status}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func validateUpdateRequest(serial, confirmation string) error {
	if serial == "" {
		return fmt.Errorf("-update requires -serial so the same printer can be found after restart")
	}
	if confirmation == "" {
		return fmt.Errorf("-update requires -confirm-update with the selected serial number")
	}
	if confirmation != serial {
		return fmt.Errorf("-confirm-update %q does not match -serial %q", confirmation, serial)
	}
	return nil
}
