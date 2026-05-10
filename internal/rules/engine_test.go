package rules

import (
	"sync"
	"testing"
	"time"
)

func resetEngineForTest() {
	engineMu.Lock()
	defer engineMu.Unlock()
	journeys = make(map[string]*journeyState)
	violationCooldowns = make(map[string]time.Time)
	configOnce = sync.Once{}
	configErr = nil
	routes = nil
}

func TestEvaluateDetectionCreatesViolationOnlyForMatchingRuleAcrossCameras(t *testing.T) {
	resetEngineForTest()

	carResult := EvaluateDetection(Detection{
		EventID:                "car-1",
		CameraID:               1,
		VehicleType:            "car",
		LicensePlate:           "CAR123",
		LicensePlateNormalized: "CAR123",
		PlateConfidence:        1,
		VehicleConfidence:      1,
		LaneID:                 1,
		LaneRole:               "right_restricted",
		CapturedAt:             "2026-05-10T21:00:00+07:00",
	})
	if len(carResult.Alerts) != 0 || carResult.Candidate != nil || carResult.Violation != nil {
		t.Fatalf("expected car detection to produce no rule events, got %+v", carResult)
	}

	firstTruckResult := EvaluateDetection(Detection{
		EventID:                "truck-1",
		CameraID:               1,
		VehicleType:            "truck",
		LicensePlate:           "TRUCK123",
		LicensePlateNormalized: "TRUCK123",
		PlateConfidence:        1,
		VehicleConfidence:      1,
		LaneID:                 1,
		LaneRole:               "right_restricted",
		CapturedAt:             "2026-05-10T21:00:00+07:00",
	})
	if firstTruckResult.Candidate == nil {
		t.Fatal("expected first truck sighting to create candidate journey")
	}
	if len(firstTruckResult.Alerts) != 0 || firstTruckResult.Violation != nil {
		t.Fatalf("expected first truck sighting to produce no violation, got %+v", firstTruckResult)
	}

	secondTruckResult := EvaluateDetection(Detection{
		EventID:                "truck-2",
		CameraID:               2,
		VehicleType:            "truck",
		LicensePlate:           "TRUCK123",
		LicensePlateNormalized: "TRUCK123",
		PlateConfidence:        1,
		VehicleConfidence:      1,
		LaneID:                 1,
		LaneRole:               "right_restricted",
		CapturedAt:             "2026-05-10T21:00:30+07:00",
	})
	if secondTruckResult.Violation == nil {
		t.Fatal("expected second truck sighting to create violation")
	}
	if len(secondTruckResult.Alerts) != 1 {
		t.Fatalf("expected one alert, got %d", len(secondTruckResult.Alerts))
	}
	if secondTruckResult.Alerts[0].Type != "TRUCK_MONITORED_AREA_ALERT" {
		t.Fatalf("unexpected alert type: %s", secondTruckResult.Alerts[0].Type)
	}
}

func TestEvaluateDetectionRejectsWrongLaneAndCameraOrder(t *testing.T) {
	resetEngineForTest()

	normalLaneResult := EvaluateDetection(Detection{
		EventID:                "truck-normal",
		CameraID:               1,
		VehicleType:            "truck",
		LicensePlate:           "TRUCK456",
		LicensePlateNormalized: "TRUCK456",
		PlateConfidence:        1,
		VehicleConfidence:      1,
		LaneID:                 2,
		LaneRole:               "normal",
		CapturedAt:             "2026-05-10T21:00:00+07:00",
	})
	if normalLaneResult.Candidate != nil || normalLaneResult.Violation != nil || len(normalLaneResult.Alerts) != 0 {
		t.Fatalf("expected truck outside configured area to produce no rule events, got %+v", normalLaneResult)
	}

	firstOutOfOrder := EvaluateDetection(Detection{
		EventID:                "truck-order-2",
		CameraID:               2,
		VehicleType:            "truck",
		LicensePlate:           "TRUCK789",
		LicensePlateNormalized: "TRUCK789",
		PlateConfidence:        1,
		VehicleConfidence:      1,
		LaneID:                 1,
		LaneRole:               "right_restricted",
		CapturedAt:             "2026-05-10T21:00:00+07:00",
	})
	if firstOutOfOrder.Candidate == nil {
		t.Fatal("expected out-of-order first sighting to still be tracked as candidate")
	}

	secondOutOfOrder := EvaluateDetection(Detection{
		EventID:                "truck-order-1",
		CameraID:               1,
		VehicleType:            "truck",
		LicensePlate:           "TRUCK789",
		LicensePlateNormalized: "TRUCK789",
		PlateConfidence:        1,
		VehicleConfidence:      1,
		LaneID:                 1,
		LaneRole:               "right_restricted",
		CapturedAt:             "2026-05-10T21:00:30+07:00",
	})
	if secondOutOfOrder.Violation != nil || len(secondOutOfOrder.Alerts) != 0 {
		t.Fatalf("expected reverse camera order to produce no violation, got %+v", secondOutOfOrder)
	}
}
