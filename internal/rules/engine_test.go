package rules

import "testing"

func TestEvaluateAlertsOnlyTruckAcrossConfiguredAreas(t *testing.T) {
	plateMu.Lock()
	plateHistory = make(map[string]plateSighting)
	plateMu.Unlock()

	carAlerts := Evaluate(1, "car", 1, "right_restricted", "CAR123")
	if len(carAlerts) != 0 {
		t.Fatalf("expected car detection to produce no alerts, got %d", len(carAlerts))
	}

	firstTruckAlerts := Evaluate(1, "truck", 1, "right_restricted", "TRUCK123")
	if len(firstTruckAlerts) != 0 {
		t.Fatalf("expected first truck sighting to produce no alerts, got %d", len(firstTruckAlerts))
	}

	secondTruckAlerts := Evaluate(2, "truck", 1, "right_restricted", "TRUCK123")
	if len(secondTruckAlerts) != 1 {
		t.Fatalf("expected truck across configured cameras to produce one alert, got %d", len(secondTruckAlerts))
	}
	if secondTruckAlerts[0].Type != "TRUCK_CROSS_CAMERA_ALERT" {
		t.Fatalf("unexpected alert type: %s", secondTruckAlerts[0].Type)
	}

	normalLaneAlerts := Evaluate(1, "truck", 2, "normal", "TRUCK456")
	if len(normalLaneAlerts) != 0 {
		t.Fatalf("expected truck outside configured area to produce no alerts, got %d", len(normalLaneAlerts))
	}
}
