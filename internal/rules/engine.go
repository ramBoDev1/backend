package rules

import "fmt"

type Alert struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

// Evaluate checks if the current detection violates any active rules.
// In a real system, this would query the 'rules' table from the database
// and execute conditional logic. Here we use a prototype logic.
func Evaluate(vehicleType string, laneID int, licensePlate string) *Alert {
	// Dummy Rule: Any vehicle in Lane 1 triggers an alert for demonstration
	if laneID == 1 {
		return &Alert{
			Message: fmt.Sprintf("Alert: Vehicle detected in Lane 1. Plate: %s", licensePlate),
			Type:    "LANE_ALERT",
		}
	}

	return nil
}
