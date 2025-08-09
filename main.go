package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"html/template"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	// "github.com/gorilla/csrf"
	"github.com/gorilla/mux"
	// "github.com/gorilla/sessions"
	"github.com/redis/go-redis/v9"
)

var tmpl = template.Must(template.New("").ParseGlob("./templates/*"))

func generateRandomID(length int) (string, error) {
	b := make([]byte, length)
	_, err := rand.Read(b)
	if err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(b), nil
}

func handleCreateURL() string {
	// to generate the base62 encoding of longURL
	encodedData, err := generateRandomID(6)
	if err != nil {
		slog.Error("error occured while randomly generating id", "error", err.Error())
		return ""
	}
	slog.Info("Encoded data: ", "data", encodedData)
	return encodedData
}

func HomeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tmpl.ExecuteTemplate(w, "index.html", nil)
	}
}

func SubmitHandler(ctx context.Context, rdb *redis.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := r.ParseForm()
		if err != nil {
			slog.Error("Error while parsing form: ", "error", err.Error())
			http.Error(w, "Error while parsing form!", http.StatusBadRequest)
			return
		}

		longURL := r.FormValue("url")

		if longURL == "" {
			http.Error(w, "URL is required idiot", http.StatusBadRequest)
			return
		}

		u, err := url.ParseRequestURI(longURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			http.Error(w, "Invalid URL stupid", http.StatusBadRequest)
			return
		}

		shortURL := handleCreateURL()

		if shortURL == "" {
			http.Error(w, "Issue with generating ID", http.StatusInternalServerError)
			return
		}

		if err := rdb.Set(ctx, shortURL, longURL, 0).Err(); err != nil {
			slog.Error("error while setting key!", "shortURL", shortURL, "longURL", longURL, "error", err.Error())
			return
		}

		if err := tmpl.ExecuteTemplate(w, "index.html", map[string]string{"ShortURL": "http://localhost:8080/" + shortURL}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
}

func URLHandler(ctx context.Context, rdb *redis.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := mux.Vars(r)
		slog.Info("Received vars: ", "vars", vars)
		shortURL := vars["shortURL"]

		// find the shortURL to map to longURL

		value, err := rdb.Get(ctx, shortURL).Result()
		if err != nil {
			slog.Error("error occured while retreiving url: ", "url", shortURL)
			tmpl.ExecuteTemplate(w, "index.html", map[string]string{"ShortURL": "Your penis black af"})
			return
		}
		http.Redirect(w, r, value, http.StatusFound)
	}
}

func main() {
	// logging
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	// db
	rdb := redis.NewClient(&redis.Options{
		Addr:     "localhost:6379",
		Password: "",
		DB:       0,
	})
	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		slog.Error("Unable to connect to Redis", "error", err)
		os.Exit(1)
	}
	slog.Info("Connected to Redis")

	// server handlers
	r := mux.NewRouter()
	r.HandleFunc("/", HomeHandler()).Methods("GET")
	r.HandleFunc("/gen", SubmitHandler(ctx, rdb)).Methods("POST")
	r.HandleFunc("/{shortURL}", URLHandler(ctx, rdb)).Methods("GET")

	// sessions := sessions.NewCookieStore([]byte("c2174c5d57b56a3e29f34a179572b22591a329d892a0134f0e527d9760777174"))
	// sessions.Options.HttpOnly = true
	// sessions.Options.SameSite = http.SameSiteLaxMode
	// CSRF := csrf.Protect([]byte("c2174c5d57b56a3e29f34a179572b22591a329d892a0134f0e527d9760777174"), csrf.Secure(false), csrf.TrustedOrigins([]string{"*"}))
	srv := &http.Server{
		Addr:    ":8080",
		Handler: r,
	}

	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal("HTTP server error: ", err)
		}
		slog.Info("stopped serving new connections")
	}()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan
	shutdownCtx, shutdownRelease := context.WithTimeout(context.Background(), 5*time.Second)

	defer shutdownRelease()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("HTTP shudown error", "error", err)
	}

	slog.Info("Graceful shutdown completed")
}
