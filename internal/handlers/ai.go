package handlers

import (
	"log"

	"github.com/gofiber/fiber/v2"
	"smarttraffic-backend/internal/rules"
	"smarttraffic-backend/internal/ws"
)

type DetectionPayload struct {
	CameraID     int     `json:"camera_id"`
	TrackID      string  `json:"track_id"`
	VehicleType  string  `json:"vehicle_type"`
	LicensePlate string  `json:"license_plate"`
	LaneID       int     `json:"lane_id"`
	Speed        float64 `json:"speed"`
	ImageBase64  string  `json:"image_base64,omitempty"`
}

func HandleAIDetection(hub *ws.Hub) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var payload DetectionPayload

		if err := c.BodyParser(&payload); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "Cannot parse JSON",
			})
		}

		// 1. Process Rule Engine
		alerts := rules.Evaluate(payload.CameraID, payload.VehicleType, payload.LaneID, payload.LicensePlate)
		for _, alert := range alerts {
			hub.BroadcastData("ALERT", alert)
		}

		// 2. Push standard detection to dashboard
		hub.BroadcastData("NEW_DETECTION", payload)

		// 3. (TODO) Save to Database (TimescaleDB)
		log.Printf("Received detection: %+v\n", payload)

		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"status": "success",
		})
	}
}
