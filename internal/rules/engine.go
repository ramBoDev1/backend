package rules

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

type Alert struct {
	Message          string `json:"message"`
	Type             string `json:"type"`
	LicensePlate     string `json:"license_plate,omitempty"`
	CameraID         int    `json:"camera_id,omitempty"`
	PreviousCameraID int    `json:"previous_camera_id,omitempty"`
	FirstSeenAt      string `json:"first_seen_at,omitempty"`
	LastSeenAt       string `json:"last_seen_at,omitempty"`
}

type plateSighting struct {
	CameraID int
	SeenAt   time.Time
}

var (
	plateMu       sync.Mutex
	plateHistory  = make(map[string]plateSighting)
	revisitWindow = 30 * time.Minute
)

// Evaluate checks if the current detection violates any active rules.
// In a real system, this would query the 'rules' table from the database
// and execute conditional logic. Here we use a prototype logic.
func Evaluate(cameraID int, vehicleType string, laneID int, licensePlate string) []*Alert {
	alerts := make([]*Alert, 0, 2)

	if laneID == 1 {
		alerts = append(alerts, &Alert{
			Message:      fmt.Sprintf("Alert: Vehicle detected in Lane 1 at Camera %d. Plate: %s", cameraID, licensePlate),
			Type:         "LANE_ALERT",
			CameraID:     cameraID,
			LicensePlate: licensePlate,
		})
	}

	if alert := evaluateCrossCameraPlate(cameraID, licensePlate); alert != nil {
		alerts = append(alerts, alert)
	}

	return alerts
}

func evaluateCrossCameraPlate(cameraID int, licensePlate string) *Alert {
	normalizedPlate := normalizePlate(licensePlate)
	if normalizedPlate == "" {
		return nil
	}

	now := time.Now()

	plateMu.Lock()
	defer plateMu.Unlock()

	previous, exists := plateHistory[normalizedPlate]
	plateHistory[normalizedPlate] = plateSighting{CameraID: cameraID, SeenAt: now}

	if !exists || previous.CameraID == cameraID || now.Sub(previous.SeenAt) > revisitWindow {
		return nil
	}

	return &Alert{
		Message:          fmt.Sprintf("ทะเบียน %s ผ่านกล้อง %d หลังจากเคยผ่านกล้อง %d", licensePlate, cameraID, previous.CameraID),
		Type:             "CROSS_CAMERA_PLATE_ALERT",
		LicensePlate:     licensePlate,
		CameraID:         cameraID,
		PreviousCameraID: previous.CameraID,
		FirstSeenAt:      previous.SeenAt.Format(time.RFC3339),
		LastSeenAt:       now.Format(time.RFC3339),
	}
}

func normalizePlate(licensePlate string) string {
	plate := strings.TrimSpace(strings.ToUpper(licensePlate))
	if plate == "" || plate == "UNKNOWN" || plate == "PENDING" {
		return ""
	}

	replacer := strings.NewReplacer(" ", "", "-", "", "_", "")
	return replacer.Replace(plate)
}
