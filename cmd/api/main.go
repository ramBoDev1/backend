package main

import (
	"log"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/websocket/v2"

	"smarttraffic-backend/internal/handlers"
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

	// REST API Group
	api := app.Group("/api/v1")
	
	// Endpoint for AI Engine
	api.Post("/detections", handlers.HandleAIDetection(hub))

	// WebSocket Endpoint
	app.Get("/ws", websocket.New(func(c *websocket.Conn) {
		ws.HandleConnections(hub, c)
	}))

	log.Println("Server started on :8080")
	log.Fatal(app.Listen(":8080"))
}
