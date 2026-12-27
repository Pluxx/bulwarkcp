// The sample app of test/vm/apps_panel.py: notes in PostgreSQL, a file in a volume, events and a WebSocket.
package main

import (
	"database/sql"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	_ "github.com/lib/pq"
)

func main() {
	db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		migrate(db)
		return
	}
	log.Println("started with", os.Getenv("API_KEY"), "and", os.Getenv("DATABASE_URL")) // the panel must hide both
	http.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		if err := db.Ping(); err != nil || broken == "health" {
			http.Error(w, "not healthy", http.StatusServiceUnavailable)
		}
	})
	http.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, version) })
	http.HandleFunc("GET /env", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, os.Getenv(r.FormValue("name"))) })
	http.HandleFunc("GET /notes", func(w http.ResponseWriter, _ *http.Request) {
		var all sql.NullString
		if err := db.QueryRow(`SELECT string_agg(text, ',' ORDER BY id) FROM notes`).Scan(&all); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, all.String)
	})
	http.HandleFunc("POST /notes", func(w http.ResponseWriter, r *http.Request) {
		text, _ := io.ReadAll(r.Body)
		if _, err := db.Exec(`INSERT INTO notes (text) VALUES ($1)`, string(text)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	http.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			text, _ := io.ReadAll(r.Body)
			if err := os.WriteFile("/data/file", text, 0o600); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
			return
		}
		text, _ := os.ReadFile("/data/file")
		w.Write(text)
	})
	http.HandleFunc("POST /upload", func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		fmt.Fprint(w, n)
	})
	http.HandleFunc("GET /events", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := range 3 {
			fmt.Fprintf(w, "data: %d\n\n", i)
			w.(http.Flusher).Flush()
			time.Sleep(time.Second)
		}
	})
	http.HandleFunc("GET /socket", func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "no upgrade", http.StatusBadRequest)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		fmt.Fprint(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\nhello")
	})
	// What the container can reach and change.
	http.HandleFunc("GET /reach", func(w http.ResponseWriter, r *http.Request) {
		conn, err := net.DialTimeout("tcp", r.FormValue("address"), 2*time.Second)
		if err != nil {
			fmt.Fprint(w, "no")
			return
		}
		conn.Close()
		fmt.Fprint(w, "yes")
	})
	http.HandleFunc("GET /self", func(w http.ResponseWriter, _ *http.Request) {
		status, _ := os.ReadFile("/proc/self/status")
		_, socket := os.Stat("/var/run/docker.sock")
		fmt.Fprintf(w, "uid=%d root_writable=%t socket=%t\n%s", os.Getuid(), os.WriteFile("/x", nil, 0o600) == nil, socket == nil, status)
	})
	log.Fatal(http.ListenAndServe(":8080", nil))
}

func migrate(db *sql.DB) {
	if broken == "migration" { // it changes the database before it fails
		if _, err := db.Exec(`DROP TABLE notes`); err != nil {
			log.Print(err)
		}
		log.Fatal("the migration is broken")
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS notes (id serial PRIMARY KEY, text text NOT NULL)`); err != nil {
		log.Fatal(err)
	}
	log.Print("migrated to ", version)
}
