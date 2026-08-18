package transfer

import (
	"context"
	"testing"
)

func TestSimulateReconstructsPayload(t *testing.T) {
	payload := make([]byte, 600)
	for index := range payload {
		payload[index] = byte(index)
	}
	descriptor := testDescriptor(t, "FP-MAIN", len(payload))

	simulation, err := Simulate(context.Background(), descriptor, payload, 300)
	if err != nil {
		t.Fatal(err)
	}
	if !simulation.Verified || simulation.ChunkFrames != 2 || simulation.StatusesRead != 3 {
		t.Fatalf("unexpected simulation: %+v", simulation)
	}
	if simulation.OutputFrames != 6 || simulation.OutputBytes != 740 {
		t.Fatalf("unexpected transcript size: %+v", simulation)
	}
	if simulation.PayloadSHA256 != simulation.ReconstructedPayloadSHA256 {
		t.Fatalf("payload reconstruction differs: %+v", simulation)
	}
}

func TestSimulateRejectsInvalidBatchLength(t *testing.T) {
	if _, err := Simulate(context.Background(), nil, nil, 0); err == nil {
		t.Fatal("expected a batch-length error")
	}
}
