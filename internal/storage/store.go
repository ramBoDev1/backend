package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"time"

	_ "github.com/lib/pq"
	"smarttraffic-backend/internal/rules"
)

type Store struct {
	db *sql.DB
}

type DetectionRecord struct {
	EventID                  string
	CameraID                 int
	TrackID                  string
	VehicleType              string
	VehicleConfidence        float64
	LicensePlate             string
	LicensePlateNormalized   string
	PlateConfidence          float64
	PlateDetectionConfidence float64
	OCRConfidence            float64
	OCRCharCount             int
	LaneID                   int
	LaneRole                 string
	LaneConfidence           float64
	BBox                     []float64
	Speed                    float64
	CapturedAt               time.Time
	ImageBase64              string
	PlateImageBase64         string
}

func OpenFromEnv(ctx context.Context) (*Store, error) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		host := env("DB_HOST", "localhost")
		port := env("DB_PORT", "5432")
		user := env("DB_USER", "admin")
		password := env("DB_PASSWORD", "password")
		name := env("DB_NAME", "smart_traffic")
		sslMode := env("DB_SSLMODE", "disable")
		dsn = fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=%s", host, port, user, password, name, sslMode)
	}

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)

	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}

	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) Migrate(ctx context.Context) error {
	statements := []string{
		`CREATE EXTENSION IF NOT EXISTS timescaledb`,
		`CREATE TABLE IF NOT EXISTS cameras (
			id INT PRIMARY KEY,
			name VARCHAR(255) NOT NULL,
			rtsp_url TEXT NOT NULL DEFAULT '',
			status VARCHAR(50) DEFAULT 'online',
			created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE IF NOT EXISTS vehicles (
			id SERIAL PRIMARY KEY,
			track_id VARCHAR(100),
			license_plate VARCHAR(100),
			vehicle_type VARCHAR(50),
			color VARCHAR(50),
			first_seen TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE IF NOT EXISTS detections (
			time TIMESTAMPTZ NOT NULL DEFAULT now(),
			camera_id INT REFERENCES cameras(id),
			vehicle_id INT REFERENCES vehicles(id),
			lane_id INT,
			speed DECIMAL(8,2),
			confidence DECIMAL(5,4)
		)`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS event_id TEXT`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS track_id TEXT`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS vehicle_type TEXT`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS vehicle_confidence DOUBLE PRECISION DEFAULT 0`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS license_plate_raw TEXT`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS license_plate_normalized TEXT`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS plate_confidence DOUBLE PRECISION DEFAULT 0`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS plate_detection_confidence DOUBLE PRECISION DEFAULT 0`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS ocr_confidence DOUBLE PRECISION DEFAULT 0`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS ocr_char_count INT DEFAULT 0`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS ai_lane_id INT`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS lane_role TEXT`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS lane_confidence DOUBLE PRECISION DEFAULT 0`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS bbox_json JSONB`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS image_base64 TEXT`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS plate_image_base64 TEXT`,
		`ALTER TABLE detections ADD COLUMN IF NOT EXISTS created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP`,
		`SELECT create_hypertable('detections', 'time', if_not_exists => TRUE)`,
		`CREATE TABLE IF NOT EXISTS detection_event_keys (
			event_id TEXT PRIMARY KEY,
			created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_detections_event_id ON detections(event_id)`,
		`CREATE INDEX IF NOT EXISTS idx_detections_plate_time ON detections(license_plate_normalized, time DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_detections_camera_time ON detections(camera_id, time DESC)`,
		`CREATE TABLE IF NOT EXISTS vehicle_journeys (
			id SERIAL PRIMARY KEY,
			journey_key TEXT UNIQUE NOT NULL,
			route_id TEXT NOT NULL,
			rule_id TEXT NOT NULL,
			license_plate_normalized TEXT NOT NULL,
			vehicle_type TEXT NOT NULL,
			status TEXT NOT NULL,
			first_camera_id INT,
			first_detection_id TEXT,
			first_seen_at TIMESTAMPTZ,
			last_camera_id INT,
			last_detection_id TEXT,
			last_seen_at TIMESTAMPTZ,
			evidence_json JSONB,
			updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
			created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_vehicle_journeys_plate ON vehicle_journeys(license_plate_normalized, updated_at DESC)`,
		`CREATE TABLE IF NOT EXISTS violations (
			id SERIAL PRIMARY KEY,
			violation_key TEXT UNIQUE NOT NULL,
			route_id TEXT NOT NULL,
			rule_id TEXT NOT NULL,
			license_plate_normalized TEXT NOT NULL,
			vehicle_type TEXT NOT NULL,
			violation_type TEXT NOT NULL,
			camera_ids JSONB,
			detection_ids JSONB,
			started_at TIMESTAMPTZ,
			ended_at TIMESTAMPTZ,
			travel_seconds BIGINT,
			evidence_json JSONB,
			status TEXT DEFAULT 'new',
			created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_violations_plate ON violations(license_plate_normalized, created_at DESC)`,
	}

	for _, statement := range statements {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}

	return nil
}

func (s *Store) SaveDetection(ctx context.Context, record DetectionRecord) (bool, error) {
	if s == nil {
		return true, nil
	}

	if record.EventID != "" {
		result, err := s.db.ExecContext(ctx, `
			INSERT INTO detection_event_keys (event_id)
			VALUES ($1)
			ON CONFLICT (event_id) DO NOTHING
		`, record.EventID)
		if err != nil {
			return false, err
		}
		rowsAffected, err := result.RowsAffected()
		if err != nil {
			return false, err
		}
		if rowsAffected == 0 {
			return false, nil
		}
	}

	if err := s.ensureCamera(ctx, record.CameraID); err != nil {
		return false, err
	}

	vehicleID, err := s.ensureVehicle(ctx, record)
	if err != nil {
		return false, err
	}

	bboxJSON, err := json.Marshal(record.BBox)
	if err != nil {
		return false, err
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO detections (
			time, camera_id, vehicle_id, lane_id, speed, confidence,
			event_id, track_id, vehicle_type, vehicle_confidence,
			license_plate_raw, license_plate_normalized,
			plate_confidence, plate_detection_confidence, ocr_confidence, ocr_char_count,
			ai_lane_id, lane_role, lane_confidence, bbox_json,
			image_base64, plate_image_base64
		)
		VALUES (
			$1, $2, $3, NULL, $4, $5,
			$6, $7, $8, $9,
			$10, $11,
			$12, $13, $14, $15,
			$16, $17, $18, $19,
			$20, $21
		)
	`,
		record.CapturedAt, record.CameraID, vehicleID, record.Speed, record.VehicleConfidence,
		nullIfEmpty(record.EventID), record.TrackID, record.VehicleType, record.VehicleConfidence,
		record.LicensePlate, nullIfEmpty(record.LicensePlateNormalized),
		record.PlateConfidence, record.PlateDetectionConfidence, record.OCRConfidence, record.OCRCharCount,
		record.LaneID, record.LaneRole, record.LaneConfidence, bboxJSON,
		nullIfEmpty(record.ImageBase64), nullIfEmpty(record.PlateImageBase64),
	)
	return err == nil, err
}

func (s *Store) SaveCandidateJourney(ctx context.Context, candidate *rules.CandidateJourneyEvent) error {
	if s == nil || candidate == nil {
		return nil
	}

	evidenceJSON, err := json.Marshal(candidate)
	if err != nil {
		return err
	}

	first, last := firstLastSightings(candidate.Sightings)
	journeyKey := fmt.Sprintf("%s:%s:%s", candidate.RouteID, candidate.RuleID, candidate.LicensePlateNormalized)

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO vehicle_journeys (
			journey_key, route_id, rule_id, license_plate_normalized, vehicle_type, status,
			first_camera_id, first_detection_id, first_seen_at,
			last_camera_id, last_detection_id, last_seen_at,
			evidence_json, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, now())
		ON CONFLICT (journey_key) DO UPDATE SET
			status = EXCLUDED.status,
			last_camera_id = EXCLUDED.last_camera_id,
			last_detection_id = EXCLUDED.last_detection_id,
			last_seen_at = EXCLUDED.last_seen_at,
			evidence_json = EXCLUDED.evidence_json,
			updated_at = now()
	`,
		journeyKey, candidate.RouteID, candidate.RuleID, candidate.LicensePlateNormalized, candidate.VehicleType, candidate.Status,
		first.CameraID, first.EventID, parseTimeOrNil(first.CapturedAt),
		last.CameraID, last.EventID, parseTimeOrNil(last.CapturedAt),
		evidenceJSON,
	)
	return err
}

func (s *Store) SaveViolation(ctx context.Context, violation *rules.ViolationEvent) error {
	if s == nil || violation == nil {
		return nil
	}

	evidenceJSON, err := json.Marshal(violation)
	if err != nil {
		return err
	}
	cameraIDsJSON, err := json.Marshal(violation.CameraIDs)
	if err != nil {
		return err
	}
	detectionIDsJSON, err := json.Marshal(violation.DetectionIDs)
	if err != nil {
		return err
	}

	violationKey := fmt.Sprintf("%s:%s:%s:%s", violation.RouteID, violation.RuleID, violation.LicensePlateNormalized, violation.StartedAt)
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO violations (
			violation_key, route_id, rule_id, license_plate_normalized, vehicle_type, violation_type,
			camera_ids, detection_ids, started_at, ended_at, travel_seconds, evidence_json, status
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, 'new')
		ON CONFLICT (violation_key) DO NOTHING
	`,
		violationKey, violation.RouteID, violation.RuleID, violation.LicensePlateNormalized, violation.VehicleType, violation.Type,
		cameraIDsJSON, detectionIDsJSON, parseTimeOrNil(violation.StartedAt), parseTimeOrNil(violation.EndedAt), violation.TravelSeconds, evidenceJSON,
	)
	return err
}

func (s *Store) ensureCamera(ctx context.Context, cameraID int) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO cameras (id, name, rtsp_url, status)
		VALUES ($1, $2, '', 'online')
		ON CONFLICT (id) DO UPDATE SET status = 'online'
	`, cameraID, fmt.Sprintf("Camera %d", cameraID))
	return err
}

func (s *Store) ensureVehicle(ctx context.Context, record DetectionRecord) (int, error) {
	var id int
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO vehicles (track_id, license_plate, vehicle_type)
		VALUES ($1, $2, $3)
		RETURNING id
	`, record.TrackID, record.LicensePlateNormalized, record.VehicleType).Scan(&id)
	return id, err
}

func firstLastSightings(sightings []rules.CameraSighting) (rules.CameraSighting, rules.CameraSighting) {
	if len(sightings) == 0 {
		return rules.CameraSighting{}, rules.CameraSighting{}
	}
	return sightings[0], sightings[len(sightings)-1]
}

func parseTimeOrNil(value string) any {
	if value == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return nil
	}
	return parsed
}

func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func env(name string, fallback string) string {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	return value
}
