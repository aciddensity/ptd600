package updates

import (
	"testing"

	"brother-d600-updater/internal/pd3"
	"brother-d600-updater/internal/ptouch"
)

func TestBuildPlan(t *testing.T) {
	installedMain := pd3.Header{
		DeviceIdentity:   "306a30",
		PTD600Compatible: true,
		TargetCode:       "000006",
		IntegrityField:   "0000ff21",
		PayloadLength:    0x57ff80,
		BuildTimestamp:   "2016-06-01T00:00:00Z",
		Component:        "FP-MAIN",
		Version:          "V0102ALL_USA",
	}
	installedFont := pd3.Header{
		HeaderSHA256:     "matching-header",
		DeviceIdentity:   "306a30",
		PTD600Compatible: true,
		TargetCode:       "000003",
		IntegrityField:   "0000362a",
		PayloadLength:    0x500000,
		BuildTimestamp:   "2016-04-24T01:27:25.73Z",
		Component:        "FP-FONT",
		Version:          "V0101ALL_USA",
	}
	inventory := ptouch.FileList{Records: []ptouch.FileRecord{{Descriptor: &installedMain}, {Descriptor: &installedFont}}}
	updatePackage := Package{Path: "updates.zip", PDZ: []PDZ{{Images: []Image{
		{Header: pd3.Header{DeviceIdentity: "306a30", PTD600Compatible: true, TargetCode: "000006", Component: "FP-MAIN", Version: "V0104ALL_USA"}},
		{Header: installedFont},
	}}}}

	plan, err := BuildPlan(updatePackage, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Actions[0].Decision != "update" {
		t.Fatalf("MAIN decision = %q", plan.Actions[0].Decision)
	}
	if plan.Actions[1].Decision != "current" {
		t.Fatalf("FONT decision = %q", plan.Actions[1].Decision)
	}
}
