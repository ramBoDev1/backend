package main

import (
	"context"
	"log"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/websocket/v2"

	"smarttraffic-backend/internal/handlers"
	"smarttraffic-backend/internal/storage"
	"smarttraffic-backend/internal/ws"
)

func main() {
	app := fiber.New()

	app.Use(cors.New(cors.Config{
		AllowOrigins: "*",
	}))

	// Setup WebSocket Hub
	hub := ws.NewHub()
	go hub.Run()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	store, err := storage.OpenFromEnv(ctx)
	cancel()
	if err != nil {
		log.Printf("Database disabled: %v", err)
	} else {
		defer store.Close()
		migrationCtx, migrationCancel := context.WithTimeout(context.Background(), 15*time.Second)
		if err := store.Migrate(migrationCtx); err != nil {
			log.Printf("Database migration failed: %v", err)
			store.Close()
			store = nil
		} else {
			log.Println("Database connected and migrated")
		}
		migrationCancel()
	}

	// REST API Group
	api := app.Group("/api/v1")

	// Endpoint for AI Engine
	api.Post("/detections", handlers.HandleAIDetection(hub, store))

	// WebSocket Endpoint
	app.Get("/ws", websocket.New(func(c *websocket.Conn) {
		ws.HandleConnections(hub, c)
	}))

	log.Println("Server started on :8080")
	log.Fatal(app.Listen(":8080"))
}
