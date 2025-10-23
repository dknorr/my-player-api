package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/gorilla/mux"
)

var (
	s3Client   *s3.Client
	bucketName string
)

type Video struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	Thumbnail    string    `json:"thumbnail"`
	Size         int64     `json:"size"`
	LastModified time.Time `json:"lastModified"`
}

// Middleware for authentication
func authMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		token := strings.TrimPrefix(authHeader, "Bearer ")

		if token == "" {
			http.Error(w, `{"error": "Unauthorized"}`, http.StatusUnauthorized)
			return
		}

		// TODO: Implement your token verification here
		// For demo, we'll just pass through

		next(w, r)
	}
}

// CORS middleware
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// List all videos from S3
func listVideosHandler(w http.ResponseWriter, r *http.Request) {
	ctx := context.Background()

	input := &s3.ListObjectsV2Input{
		Bucket: aws.String(bucketName),
		Prefix: aws.String("videos/"), // Adjust based on your S3 structure
	}

	result, err := s3Client.ListObjectsV2(ctx, input)
	if err != nil {
		log.Printf("Error listing videos: %v", err)
		http.Error(w, `{"error": "Failed to fetch videos"}`, http.StatusInternalServerError)
		return
	}

	videos := []Video{}
	videoRegex := regexp.MustCompile(`(?i)\.(mp4|webm|mov)$`)

	for _, item := range result.Contents {
		if videoRegex.MatchString(*item.Key) {
			title := filepath.Base(*item.Key)
			title = strings.TrimSuffix(title, filepath.Ext(title))

			videos = append(videos, Video{
				ID:           *item.Key,
				Title:        title,
				Thumbnail:    fmt.Sprintf("/api/thumbnails/%s", *item.Key),
				Size:         *item.Size,
				LastModified: *item.LastModified,
			})
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(videos)
}

// Stream video with range support for seeking
func streamVideoHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	videoID := vars["videoId"]
	ctx := context.Background()

	// Get video metadata
	headInput := &s3.HeadObjectInput{
		Bucket: aws.String(bucketName),
		Key:    aws.String(videoID),
	}

	headResult, err := s3Client.HeadObject(ctx, headInput)
	if err != nil {
		log.Printf("Error getting video metadata: %v", err)
		http.Error(w, `{"error": "Video not found"}`, http.StatusNotFound)
		return
	}

	fileSize := *headResult.ContentLength
	contentType := "video/mp4"
	if headResult.ContentType != nil {
		contentType = *headResult.ContentType
	}

	// Handle range requests
	rangeHeader := r.Header.Get("Range")

	if rangeHeader != "" {
		// Parse range header (e.g., "bytes=0-1023")
		rangeHeader = strings.TrimPrefix(rangeHeader, "bytes=")
		parts := strings.Split(rangeHeader, "-")

		start, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			http.Error(w, "Invalid range", http.StatusBadRequest)
			return
		}

		end := fileSize - 1
		if len(parts) > 1 && parts[1] != "" {
			end, err = strconv.ParseInt(parts[1], 10, 64)
			if err != nil {
				http.Error(w, "Invalid range", http.StatusBadRequest)
				return
			}
		}

		chunkSize := end - start + 1

		// Get video chunk from S3
		getInput := &s3.GetObjectInput{
			Bucket: aws.String(bucketName),
			Key:    aws.String(videoID),
			Range:  aws.String(fmt.Sprintf("bytes=%d-%d", start, end)),
		}

		result, err := s3Client.GetObject(ctx, getInput)
		if err != nil {
			log.Printf("Error streaming video: %v", err)
			http.Error(w, `{"error": "Failed to stream video"}`, http.StatusInternalServerError)
			return
		}
		defer result.Body.Close()

		// Set headers for partial content
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, fileSize))
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", strconv.FormatInt(chunkSize, 10))
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(http.StatusPartialContent)

		// Stream the chunk
		io.Copy(w, result.Body)
	} else {
		// Stream entire file
		getInput := &s3.GetObjectInput{
			Bucket: aws.String(bucketName),
			Key:    aws.String(videoID),
		}

		result, err := s3Client.GetObject(ctx, getInput)
		if err != nil {
			log.Printf("Error streaming video: %v", err)
			http.Error(w, `{"error": "Failed to stream video"}`, http.StatusInternalServerError)
			return
		}
		defer result.Body.Close()

		w.Header().Set("Content-Length", strconv.FormatInt(fileSize, 10))
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Accept-Ranges", "bytes")
		w.WriteHeader(http.StatusOK)

		io.Copy(w, result.Body)
	}
}

// Generate signed URL (alternative approach with expiring links)
func signedURLHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	videoID := vars["videoId"]
	ctx := context.Background()

	// Create presigned URL
	presignClient := s3.NewPresignClient(s3Client)

	presignResult, err := presignClient.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(bucketName),
		Key:    aws.String(videoID),
	}, func(opts *s3.PresignOptions) {
		opts.Expires = time.Duration(3600 * time.Second) // 1 hour
	})

	if err != nil {
		log.Printf("Error generating signed URL: %v", err)
		http.Error(w, `{"error": "Failed to generate signed URL"}`, http.StatusInternalServerError)
		return
	}

	response := map[string]interface{}{
		"url":       presignResult.URL,
		"expiresIn": 3600,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// Get thumbnail
func getThumbnailHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	videoID := vars["videoId"]
	ctx := context.Background()

	// Assume thumbnail has same name as video but with .jpg extension
	thumbnailKey := strings.TrimSuffix(videoID, filepath.Ext(videoID)) + ".jpg"

	getInput := &s3.GetObjectInput{
		Bucket: aws.String(bucketName),
		Key:    aws.String(thumbnailKey),
	}

	result, err := s3Client.GetObject(ctx, getInput)
	if err != nil {
		http.Error(w, `{"error": "Thumbnail not found"}`, http.StatusNotFound)
		return
	}
	defer result.Body.Close()

	contentType := "image/jpeg"
	if result.ContentType != nil {
		contentType = *result.ContentType
	}

	w.Header().Set("Content-Type", contentType)
	if result.ContentLength != nil {
		w.Header().Set("Content-Length", strconv.FormatInt(*result.ContentLength, 10))
	}

	io.Copy(w, result.Body)
}

func main() {
	// Load AWS configuration
	cfg, err := config.LoadDefaultConfig(context.Background(),
		config.WithRegion(os.Getenv("AWS_REGION")),
	)
	if err != nil {
		log.Fatalf("Unable to load SDK config: %v", err)
	}

	s3Client = s3.NewFromConfig(cfg)
	bucketName = os.Getenv("S3_BUCKET_NAME")

	if bucketName == "" {
		log.Fatal("S3_BUCKET_NAME environment variable is required")
	}

	// Setup router
	r := mux.NewRouter()

	// API routes with authentication
	r.HandleFunc("/api/videos", authMiddleware(listVideosHandler)).Methods("GET")
	r.HandleFunc("/api/videos/{videoId}/stream", authMiddleware(streamVideoHandler)).Methods("GET")
	r.HandleFunc("/api/videos/{videoId}/signed-url", authMiddleware(signedURLHandler)).Methods("GET")
	r.HandleFunc("/api/thumbnails/{videoId}", authMiddleware(getThumbnailHandler)).Methods("GET")

	// Health check
	r.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	}).Methods("GET")

	// Apply CORS middleware
	handler := corsMiddleware(r)

	// Start server
	port := os.Getenv("PORT")
	if port == "" {
		port = "3000"
	}

	log.Printf("Server starting on port %s", port)
	log.Fatal(http.ListenAndServe(":"+port, handler))
}

/*
Environment variables needed:
- AWS_ACCESS_KEY_ID
- AWS_SECRET_ACCESS_KEY
- AWS_REGION (e.g., us-east-1)
- S3_BUCKET_NAME
- PORT (optional, defaults to 3000)
*/