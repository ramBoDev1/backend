package rules

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Detection struct {
	EventID                string
	CameraID               int
	TrackID                string
	VehicleType            string
	LicensePlate           string
	LicensePlateNormalized string
	PlateConfidence        float64
	VehicleConfidence      float64
	LaneID                 int
	LaneRole               string
	CapturedAt             string
}

type EvaluationResult struct {
	Alerts    []*Alert
	Candidate *CandidateJourneyEvent
	Violation *ViolationEvent
}

type Alert struct {
	Message          string `json:"message"`
	Type             string `json:"type"`
	LicensePlate     string `json:"license_plate,omitempty"`
	CameraID         int    `json:"camera_id,omitempty"`
	PreviousCameraID int    `json:"previous_camera_id,omitempty"`
	FirstSeenAt      string `json:"first_seen_at,omitempty"`
	LastSeenAt       string `json:"last_seen_at,omitempty"`
	RouteID          string `json:"route_id,omitempty"`
	RuleID           string `json:"rule_id,omitempty"`
}

type CandidateJourneyEvent struct {
	RouteID                string           `json:"route_id"`
	RuleID                 string           `json:"rule_id"`
	LicensePlate           string           `json:"license_plate"`
	LicensePlateNormalized string           `json:"license_plate_normalized"`
	VehicleType            string           `json:"vehicle_type"`
	Status                 string           `json:"status"`
	RequiredCameraCount    int              `json:"required_camera_count"`
	Sightings              []CameraSighting `json:"sightings"`
	UpdatedAt              string           `json:"updated_at"`
}

type ViolationEvent struct {
	RouteID                string           `json:"route_id"`
	RuleID                 string           `json:"rule_id"`
	Type                   string           `json:"type"`
	LicensePlate           string           `json:"license_plate"`
	LicensePlateNormalized string           `json:"license_plate_normalized"`
	VehicleType            string           `json:"vehicle_type"`
	CameraIDs              []int            `json:"camera_ids"`
	DetectionIDs           []string         `json:"detection_ids"`
	StartedAt              string           `json:"started_at"`
	EndedAt                string           `json:"ended_at"`
	TravelSeconds          int64            `json:"travel_seconds"`
	Sightings              []CameraSighting `json:"sightings"`
}

type CameraSighting struct {
	EventID    string `json:"event_id,omitempty"`
	CameraID   int    `json:"camera_id"`
	Sequence   int    `json:"sequence"`
	LaneID     int    `json:"lane_id"`
	LaneRole   string `json:"lane_role"`
	CapturedAt string `json:"captured_at"`
}

type routeConfigFile struct {
	Routes []RouteRule `json:"routes"`
}

type RouteRule struct {
	RouteID              string      `json:"route_id"`
	Name                 string      `json:"name"`
	OrderedCameraIDs     []int       `json:"ordered_camera_ids"`
	MinTravelSeconds     int         `json:"min_travel_seconds"`
	MaxTravelSeconds     int         `json:"max_travel_seconds"`
	DetectVehicleTypes   []string    `json:"detect_vehicle_types"`
	AlertRules           []AlertRule `json:"alert_rules"`
	MinPlateConfidence   float64     `json:"min_plate_confidence"`
	MinVehicleConfidence float64     `json:"min_vehicle_confidence"`
}

type AlertRule struct {
	ID                  string   `json:"id"`
	VehicleType         string   `json:"vehicle_type"`
	LaneRoles           []string `json:"lane_roles"`
	RequiredCameraCount int      `json:"required_camera_count"`
	AlertType           string   `json:"alert_type"`
}

type journeyState struct {
	RouteID                string
	RuleID                 string
	LicensePlate           string
	LicensePlateNormalized string
	VehicleType            string
	RequiredCameraCount    int
	Sightings              []CameraSighting
	UpdatedAt              time.Time
}

var (
	engineMu           sync.Mutex
	journeys           = make(map[string]*journeyState)
	violationCooldowns = make(map[string]time.Time)

	configOnce sync.Once
	configErr  error
	routes     []RouteRule
)

func EvaluateDetection(d Detection) EvaluationResult {
	configOnce.Do(func() {
		routes, configErr = loadRoutesConfig()
	})

	if configErr != nil {
		return EvaluationResult{
			Alerts: []*Alert{{
				Message: fmt.Sprintf("Rule config error: %v", configErr),
				Type:    "RULE_CONFIG_ERROR",
			}},
		}
	}

	d.VehicleType = strings.ToLower(strings.TrimSpace(d.VehicleType))
	d.LaneRole = strings.ToLower(strings.TrimSpace(d.LaneRole))
	d.LicensePlateNormalized = normalizePlate(firstNonEmpty(d.LicensePlateNormalized, d.LicensePlate))
	if d.LicensePlateNormalized == "" {
		return EvaluationResult{}
	}

	capturedAt, err := time.Parse(time.RFC3339Nano, d.CapturedAt)
	if err != nil {
		capturedAt = time.Now()
	}

	for _, route := range routes {
		sequence, ok := route.sequenceForCamera(d.CameraID)
		if !ok {
			continue
		}
		if d.PlateConfidence < route.MinPlateConfidence || d.VehicleConfidence < route.MinVehicleConfidence {
			continue
		}

		for _, rule := range route.AlertRules {
			if !rule.matches(d.VehicleType, d.LaneRole) {
				continue
			}

			return evaluateMatchingRule(route, rule, d, sequence, capturedAt)
		}
	}

	return EvaluationResult{}
}

func Evaluate(cameraID int, vehicleType string, laneID int, laneRole string, licensePlate string) []*Alert {
	result := EvaluateDetection(Detection{
		CameraID:               cameraID,
		VehicleType:            vehicleType,
		LicensePlate:           licensePlate,
		LicensePlateNormalized: licensePlate,
		PlateConfidence:        1,
		VehicleConfidence:      1,
		LaneID:                 laneID,
		LaneRole:               laneRole,
		CapturedAt:             time.Now().Format(time.RFC3339Nano),
	})
	return result.Alerts
}

func evaluateMatchingRule(route RouteRule, rule AlertRule, d Detection, sequence int, capturedAt time.Time) EvaluationResult {
	requiredCameraCount := rule.RequiredCameraCount
	if requiredCameraCount <= 0 {
		requiredCameraCount = 2
	}

	sighting := CameraSighting{
		EventID:    d.EventID,
		CameraID:   d.CameraID,
		Sequence:   sequence,
		LaneID:     d.LaneID,
		LaneRole:   d.LaneRole,
		CapturedAt: capturedAt.Format(time.RFC3339Nano),
	}

	key := strings.Join([]string{route.RouteID, rule.ID, d.LicensePlateNormalized}, ":")
	now := time.Now()

	engineMu.Lock()
	defer engineMu.Unlock()

	cleanupExpiredJourneys(now)

	journey := journeys[key]
	if journey == nil || isJourneyExpired(journey, route, capturedAt) {
		journey = &journeyState{
			RouteID:                route.RouteID,
			RuleID:                 rule.ID,
			LicensePlate:           d.LicensePlate,
			LicensePlateNormalized: d.LicensePlateNormalized,
			VehicleType:            d.VehicleType,
			RequiredCameraCount:    requiredCameraCount,
			Sightings:              []CameraSighting{sighting},
			UpdatedAt:              now,
		}
		journeys[key] = journey
		return EvaluationResult{Candidate: journey.toEvent()}
	}

	previous := latestPreviousSighting(journey.Sightings, sequence)
	journey.upsertSighting(sighting)
	journey.UpdatedAt = now

	if previous == nil {
		return EvaluationResult{Candidate: journey.toEvent()}
	}

	previousTime, err := time.Parse(time.RFC3339Nano, previous.CapturedAt)
	if err != nil {
		return EvaluationResult{Candidate: journey.toEvent()}
	}

	travelSeconds := int64(capturedAt.Sub(previousTime).Seconds())
	if travelSeconds < int64(route.MinTravelSeconds) || travelSeconds > int64(route.MaxTravelSeconds) {
		return EvaluationResult{Candidate: journey.toEvent()}
	}

	if uniqueCameraCount(journey.Sightings) < requiredCameraCount {
		return EvaluationResult{Candidate: journey.toEvent()}
	}

	cooldownKey := key + ":violation"
	if lastViolationAt, exists := violationCooldowns[cooldownKey]; exists && now.Sub(lastViolationAt) < 5*time.Minute {
		return EvaluationResult{Candidate: journey.toEvent()}
	}
	violationCooldowns[cooldownKey] = now

	violation := journey.toViolation(rule.AlertType, travelSeconds)
	alert := &Alert{
		Message:          fmt.Sprintf("ทะเบียน %s เข้าเงื่อนไข %s ผ่านกล้อง %v", d.LicensePlate, rule.ID, violation.CameraIDs),
		Type:             violation.Type,
		LicensePlate:     d.LicensePlate,
		CameraID:         d.CameraID,
		PreviousCameraID: previous.CameraID,
		FirstSeenAt:      violation.StartedAt,
		LastSeenAt:       violation.EndedAt,
		RouteID:          route.RouteID,
		RuleID:           rule.ID,
	}

	return EvaluationResult{
		Alerts:    []*Alert{alert},
		Candidate: journey.toEvent(),
		Violation: violation,
	}
}

func loadRoutesConfig() ([]RouteRule, error) {
	configPath := os.Getenv("ROUTES_CONFIG_PATH")
	if configPath == "" {
		configPath = filepath.Join("..", "ai_engine", "routes_config.json")
	}

	file, err := os.ReadFile(configPath)
	if err != nil {
		return defaultRoutes(), nil
	}

	var config routeConfigFile
	if err := json.Unmarshal(file, &config); err != nil {
		return nil, err
	}
	if len(config.Routes) == 0 {
		return defaultRoutes(), nil
	}

	for routeIndex := range config.Routes {
		normalizeRoute(&config.Routes[routeIndex])
	}
	return config.Routes, nil
}

func defaultRoutes() []RouteRule {
	routes := []RouteRule{{
		RouteID:              "route_a",
		Name:                 "Default monitored route",
		OrderedCameraIDs:     []int{1, 2},
		MinTravelSeconds:     20,
		MaxTravelSeconds:     900,
		DetectVehicleTypes:   []string{"car", "motorcycle", "bus", "truck"},
		MinPlateConfidence:   0.75,
		MinVehicleConfidence: 0.6,
		AlertRules: []AlertRule{{
			ID:                  "truck_in_monitored_area",
			VehicleType:         "truck",
			LaneRoles:           []string{"right_restricted"},
			RequiredCameraCount: 2,
			AlertType:           "TRUCK_MONITORED_AREA_ALERT",
		}},
	}}
	return routes
}

func normalizeRoute(route *RouteRule) {
	if route.MinTravelSeconds < 0 {
		route.MinTravelSeconds = 0
	}
	if route.MaxTravelSeconds <= 0 {
		route.MaxTravelSeconds = 900
	}
	if route.MinPlateConfidence == 0 {
		route.MinPlateConfidence = 0.75
	}
	if route.MinVehicleConfidence == 0 {
		route.MinVehicleConfidence = 0.6
	}
	for ruleIndex := range route.AlertRules {
		rule := &route.AlertRules[ruleIndex]
		rule.VehicleType = strings.ToLower(strings.TrimSpace(rule.VehicleType))
		if rule.RequiredCameraCount <= 0 {
			rule.RequiredCameraCount = 2
		}
		if rule.AlertType == "" {
			rule.AlertType = "VIOLATION_CREATED"
		}
		for roleIndex := range rule.LaneRoles {
			rule.LaneRoles[roleIndex] = strings.ToLower(strings.TrimSpace(rule.LaneRoles[roleIndex]))
		}
	}
}

func (route RouteRule) sequenceForCamera(cameraID int) (int, bool) {
	for index, configuredCameraID := range route.OrderedCameraIDs {
		if configuredCameraID == cameraID {
			return index + 1, true
		}
	}
	return 0, false
}

func (rule AlertRule) matches(vehicleType string, laneRole string) bool {
	if rule.VehicleType != "" && rule.VehicleType != vehicleType {
		return false
	}
	if len(rule.LaneRoles) == 0 {
		return true
	}
	for _, role := range rule.LaneRoles {
		if role == laneRole {
			return true
		}
	}
	return false
}

func latestPreviousSighting(sightings []CameraSighting, sequence int) *CameraSighting {
	var best *CameraSighting
	for index := range sightings {
		sighting := sightings[index]
		if sighting.Sequence >= sequence {
			continue
		}
		if best == nil || sighting.Sequence > best.Sequence {
			best = &sighting
		}
	}
	return best
}

func (journey *journeyState) upsertSighting(sighting CameraSighting) {
	for index := range journey.Sightings {
		if journey.Sightings[index].CameraID == sighting.CameraID {
			journey.Sightings[index] = sighting
			return
		}
	}
	journey.Sightings = append(journey.Sightings, sighting)
}

func (journey *journeyState) toEvent() *CandidateJourneyEvent {
	return &CandidateJourneyEvent{
		RouteID:                journey.RouteID,
		RuleID:                 journey.RuleID,
		LicensePlate:           journey.LicensePlate,
		LicensePlateNormalized: journey.LicensePlateNormalized,
		VehicleType:            journey.VehicleType,
		Status:                 "candidate",
		RequiredCameraCount:    journey.RequiredCameraCount,
		Sightings:              append([]CameraSighting(nil), journey.Sightings...),
		UpdatedAt:              journey.UpdatedAt.Format(time.RFC3339Nano),
	}
}

func (journey *journeyState) toViolation(alertType string, travelSeconds int64) *ViolationEvent {
	sightings := append([]CameraSighting(nil), journey.Sightings...)
	cameraIDs := make([]int, 0, len(sightings))
	detectionIDs := make([]string, 0, len(sightings))
	for _, sighting := range sightings {
		cameraIDs = append(cameraIDs, sighting.CameraID)
		detectionIDs = append(detectionIDs, sighting.EventID)
	}

	startedAt := ""
	endedAt := ""
	if len(sightings) > 0 {
		startedAt = sightings[0].CapturedAt
		endedAt = sightings[len(sightings)-1].CapturedAt
	}

	return &ViolationEvent{
		RouteID:                journey.RouteID,
		RuleID:                 journey.RuleID,
		Type:                   alertType,
		LicensePlate:           journey.LicensePlate,
		LicensePlateNormalized: journey.LicensePlateNormalized,
		VehicleType:            journey.VehicleType,
		CameraIDs:              cameraIDs,
		DetectionIDs:           detectionIDs,
		StartedAt:              startedAt,
		EndedAt:                endedAt,
		TravelSeconds:          travelSeconds,
		Sightings:              sightings,
	}
}

func uniqueCameraCount(sightings []CameraSighting) int {
	seen := make(map[int]bool, len(sightings))
	for _, sighting := range sightings {
		seen[sighting.CameraID] = true
	}
	return len(seen)
}

func isJourneyExpired(journey *journeyState, route RouteRule, capturedAt time.Time) bool {
	for _, sighting := range journey.Sightings {
		sightingTime, err := time.Parse(time.RFC3339Nano, sighting.CapturedAt)
		if err != nil {
			continue
		}
		if capturedAt.Sub(sightingTime) <= time.Duration(route.MaxTravelSeconds)*time.Second {
			return false
		}
	}
	return true
}

func cleanupExpiredJourneys(now time.Time) {
	for key, journey := range journeys {
		if now.Sub(journey.UpdatedAt) > 30*time.Minute {
			delete(journeys, key)
		}
	}
	for key, lastViolationAt := range violationCooldowns {
		if now.Sub(lastViolationAt) > 30*time.Minute {
			delete(violationCooldowns, key)
		}
	}
}

func normalizePlate(licensePlate string) string {
	plate := strings.TrimSpace(strings.ToUpper(licensePlate))
	if plate == "" || plate == "UNKNOWN" || plate == "PENDING" {
		return ""
	}
	if fields := strings.Fields(plate); len(fields) > 0 {
		plate = fields[0]
	}
	replacer := strings.NewReplacer(" ", "", "-", "", "_", "")
	return replacer.Replace(plate)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
