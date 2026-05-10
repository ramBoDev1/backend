package handlers

import (
	"context"
	"log"
	"strings"
	"time"
	"unicode"

	"github.com/gofiber/fiber/v2"
	"smarttraffic-backend/internal/rules"
	"smarttraffic-backend/internal/storage"
	"smarttraffic-backend/internal/ws"
)

type DetectionPayload struct {
	EventID                  string    `json:"event_id,omitempty"`
	CameraID                 int       `json:"camera_id"`
	TrackID                  string    `json:"track_id"`
	VehicleType              string    `json:"vehicle_type"`
	VehicleConfidence        float64   `json:"vehicle_confidence,omitempty"`
	LicensePlate             string    `json:"license_plate"`
	LicensePlateNormalized   string    `json:"license_plate_normalized,omitempty"`
	PlateConfidence          float64   `json:"plate_confidence,omitempty"`
	PlateDetectionConfidence float64   `json:"plate_detection_confidence,omitempty"`
	OCRConfidence            float64   `json:"ocr_confidence,omitempty"`
	OCRCharCount             int       `json:"ocr_char_count,omitempty"`
	LaneID                   int       `json:"lane_id"`
	LaneRole                 string    `json:"lane_role,omitempty"`
	LaneConfidence           float64   `json:"lane_confidence,omitempty"`
	BBox                     []float64 `json:"bbox,omitempty"`
	Speed                    float64   `json:"speed"`
	CapturedAt               string    `json:"captured_at,omitempty"`
	ImageBase64              string    `json:"image_base64,omitempty"`
	PlateImageBase64         string    `json:"plate_image_base64,omitempty"`
}

func HandleAIDetection(hub *ws.Hub, store *storage.Store) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var payload DetectionPayload

		if err := c.BodyParser(&payload); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "Cannot parse JSON",
			})
		}

		validationErrors := normalizeAndValidateDetection(&payload)
		if len(validationErrors) > 0 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error":  "Invalid detection payload",
				"fields": validationErrors,
			})
		}

		capturedAt, _ := time.Parse(time.RFC3339Nano, payload.CapturedAt)
		if store != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			inserted, err := store.SaveDetection(ctx, storage.DetectionRecord{
				EventID:                  payload.EventID,
				CameraID:                 payload.CameraID,
				TrackID:                  payload.TrackID,
				VehicleType:              payload.VehicleType,
				VehicleConfidence:        payload.VehicleConfidence,
				LicensePlate:             payload.LicensePlate,
				LicensePlateNormalized:   payload.LicensePlateNormalized,
				PlateConfidence:          payload.PlateConfidence,
				PlateDetectionConfidence: payload.PlateDetectionConfidence,
				OCRConfidence:            payload.OCRConfidence,
				OCRCharCount:             payload.OCRCharCount,
				LaneID:                   payload.LaneID,
				LaneRole:                 payload.LaneRole,
				LaneConfidence:           payload.LaneConfidence,
				BBox:                     payload.BBox,
				Speed:                    payload.Speed,
				CapturedAt:               capturedAt,
				ImageBase64:              payload.ImageBase64,
				PlateImageBase64:         payload.PlateImageBase64,
			})
			if err != nil {
				log.Printf("Error saving detection: %v\n", err)
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
					"error": "Cannot save detection",
				})
			}
			if !inserted {
				return c.Status(fiber.StatusOK).JSON(fiber.Map{
					"status": "duplicate",
				})
			}
		}

		// 1. Process Rule Engine
		evaluation := rules.EvaluateDetection(rules.Detection{
			EventID:                payload.EventID,
			CameraID:               payload.CameraID,
			TrackID:                payload.TrackID,
			VehicleType:            payload.VehicleType,
			LicensePlate:           payload.LicensePlate,
			LicensePlateNormalized: payload.LicensePlateNormalized,
			PlateConfidence:        payload.PlateConfidence,
			VehicleConfidence:      payload.VehicleConfidence,
			LaneID:                 payload.LaneID,
			LaneRole:               payload.LaneRole,
			CapturedAt:             payload.CapturedAt,
		})
		if evaluation.Candidate != nil {
			log.Printf("Candidate journey: %+v\n", evaluation.Candidate)
			if store != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				if err := store.SaveCandidateJourney(ctx, evaluation.Candidate); err != nil {
					log.Printf("Error saving candidate journey: %v\n", err)
				}
				cancel()
			}
			hub.BroadcastData("CANDIDATE_JOURNEY", evaluation.Candidate)
		}
		if evaluation.Violation != nil {
			log.Printf("Violation created: %+v\n", evaluation.Violation)
			if store != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				if err := store.SaveViolation(ctx, evaluation.Violation); err != nil {
					log.Printf("Error saving violation: %v\n", err)
				}
				cancel()
			}
			hub.BroadcastData("VIOLATION_CREATED", evaluation.Violation)
		}
		for _, alert := range evaluation.Alerts {
			hub.BroadcastData("ALERT", alert)
		}

		// 2. Push standard detection to dashboard
		hub.BroadcastData("NEW_DETECTION", payload)

		log.Printf("Received detection: %+v\n", payload)

		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"status": "success",
		})
	}
}

func normalizeAndValidateDetection(payload *DetectionPayload) []string {
	errors := make([]string, 0)

	payload.TrackID = strings.TrimSpace(payload.TrackID)
	payload.VehicleType = strings.ToLower(strings.TrimSpace(payload.VehicleType))
	payload.LicensePlate = strings.TrimSpace(payload.LicensePlate)
	payload.LaneRole = strings.ToLower(strings.TrimSpace(payload.LaneRole))

	if payload.LaneRole == "" {
		payload.LaneRole = "normal"
	}

	normalizedPlate := normalizePlate(payload.LicensePlateNormalized)
	if normalizedPlate == "" {
		normalizedPlate = normalizePlate(payload.LicensePlate)
	}
	payload.LicensePlateNormalized = normalizedPlate
	if payload.LicensePlateNormalized == "" {
		payload.PlateConfidence = 0
	}

	if payload.CameraID <= 0 {
		errors = append(errors, "camera_id must be greater than 0")
	}
	if payload.TrackID == "" {
		errors = append(errors, "track_id is required")
	}
	if payload.VehicleType == "" {
		errors = append(errors, "vehicle_type is required")
	}
	if payload.LaneID <= 0 {
		errors = append(errors, "lane_id must be greater than 0")
	}
	if payload.CapturedAt == "" {
		errors = append(errors, "captured_at is required")
	} else if _, err := time.Parse(time.RFC3339Nano, payload.CapturedAt); err != nil {
		errors = append(errors, "captured_at must be RFC3339/RFC3339Nano")
	}
	validateRatio := func(field string, value float64) {
		if value < 0 || value > 1 {
			errors = append(errors, field+" must be between 0 and 1")
		}
	}
	validateRatio("vehicle_confidence", payload.VehicleConfidence)
	validateRatio("plate_confidence", payload.PlateConfidence)
	validateRatio("plate_detection_confidence", payload.PlateDetectionConfidence)
	validateRatio("ocr_confidence", payload.OCRConfidence)
	validateRatio("lane_confidence", payload.LaneConfidence)
	if payload.OCRCharCount < 0 {
		errors = append(errors, "ocr_char_count must be greater than or equal to 0")
	}
	if len(payload.BBox) > 0 {
		if len(payload.BBox) != 4 {
			errors = append(errors, "bbox must contain exactly 4 numbers")
		} else {
			for _, value := range payload.BBox {
				if value < 0 || value > 1 {
					errors = append(errors, "bbox values must be normalized between 0 and 1")
					break
				}
			}
		}
	}

	return errors
}

func normalizePlate(licensePlate string) string {
	plate := strings.TrimSpace(strings.ToUpper(licensePlate))
	if plate == "" || plate == "UNKNOWN" || plate == "PENDING" {
		return ""
	}

	if fields := strings.Fields(plate); len(fields) > 0 {
		plate = fields[0]
	}

	var builder strings.Builder
	for _, char := range plate {
		if unicode.IsLetter(char) || unicode.IsDigit(char) {
			builder.WriteRune(char)
		}
	}
	return builder.String()
}
