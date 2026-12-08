package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/epif4nov/terralyze/backend/parser"
)

const multipartAllowance = 1 << 20

type uploadResponse struct {
	AnalysisID   string          `json:"analysis_id"`
	ExpiresAt    time.Time       `json:"expires_at"`
	Summary      map[string]int  `json:"summary"`
	Capabilities map[string]bool `json:"capabilities"`
}

type errorResponse struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

// NewHandler shares the process-wide session budget across callers.
func NewHandler() http.Handler { return defaultHandler() }

var defaultHandler = sync.OnceValue(func() http.Handler {
	dir := os.Getenv("TERRALYZE_SESSION_DIR")
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			panic(err)
		}
		dir = filepath.Join(base, "terralyze", "sessions")
	}
	store, err := openStore(dir)
	if err != nil {
		panic(err)
	}
	return handler(store)
})

func handler(store *sessionStore) http.Handler {
	mux := http.NewServeMux()
	active := make(chan struct{}, 1)
	mux.HandleFunc("POST /api/analyze", func(w http.ResponseWriter, r *http.Request) {
		select {
		case active <- struct{}{}:
			defer func() { <-active }()
		default:
			writeError(w, 429, "analysis_busy", "Дождитесь завершения другого анализа.")
			return
		}
		analyze(w, r, store)
	})
	mux.HandleFunc("GET /api/analyses/{id}/{kind}", store.serve)
	mux.HandleFunc("GET /api/analyses/{id}/events/{event}", store.serve)
	mux.HandleFunc("DELETE /api/analyses/{id}", store.serve)
	return mux
}

func analyze(w http.ResponseWriter, r *http.Request, store *sessionStore) {
	r.Body = http.MaxBytesReader(w, r.Body, parser.MaxFileBytes+multipartAllowance)
	defer r.Body.Close()
	if r.ContentLength > parser.MaxFileBytes+multipartAllowance {
		writeTooLarge(w)
		return
	}

	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		writeInvalid(w, "Отправьте один файл в поле file формы multipart/form-data.")
		return
	}
	form, err := r.MultipartReader()
	if err != nil {
		writeInvalid(w, "Не удалось прочитать заголовок формы multipart/form-data.")
		return
	}
	part, err := form.NextRawPart()
	if err != nil {
		writeInputError(w, err)
		return
	}
	if part.FormName() != "file" || part.FileName() == "" || part.Header.Get("Content-Transfer-Encoding") != "" {
		writeInvalid(w, "Отправьте один файл в поле file без дополнительного кодирования.")
		return
	}
	ext := strings.ToLower(filepath.Ext(part.FileName()))
	if ext != ".log" && ext != ".txt" {
		writeError(w, 415, "unsupported_format", "Выберите файл .log или .txt.")
		return
	}

	summary := map[string]int{"error": 0, "warning": 0, "info": 0}
	builder, err := store.newBuilder()
	if err != nil {
		if errors.Is(err, errStoreFull) {
			writeInputError(w, err)
			return
		}
		writeError(w, 500, "internal_error", "Не удалось создать анализ.")
		return
	}
	committed := false
	defer func() {
		if !committed {
			builder.files.discard()
		}
	}()
	err = parser.Parse(part, func(event parser.Event) error {
		if err := r.Context().Err(); err != nil {
			return err
		}
		summary[event.Severity] += event.RepeatCount
		return builder.add(event)
	})
	if err != nil {
		writeInputError(w, err)
		return
	}
	if _, err := form.NextRawPart(); err != io.EOF {
		writeInputError(w, err)
		return
	}
	if summary["error"]+summary["warning"]+summary["info"] == 0 {
		writeInvalid(w, "Файл не содержит записей.")
		return
	}

	if err := builder.finish(); err != nil {
		if errors.Is(err, errStorageLimit) || errors.Is(err, errStoreFull) {
			writeInputError(w, err)
		} else {
			writeError(w, 500, "internal_error", "Не удалось сохранить анализ.")
		}
		return
	}
	builder.entries = append(builder.entries, eventIndex{data: int32(builder.written), search: int32(builder.searched)})
	analysisID := id()
	expires := time.Now().UTC().Add(15 * time.Minute)
	store.put(analysisID, &session{expires: expires, files: builder.files, entries: builder.entries, ops: builder.ops, bounds: timelineBounds(builder.ops)})
	committed = true
	writeJSON(w, http.StatusCreated, uploadResponse{
		AnalysisID:   analysisID,
		ExpiresAt:    expires,
		Summary:      summary,
		Capabilities: map[string]bool{"json": builder.hasJSON, "operations": len(builder.ops) > 0},
	})
}

func writeInputError(w http.ResponseWriter, err error) {
	var bodyLimit *http.MaxBytesError
	var diskError *os.PathError
	switch {
	case errors.Is(err, parser.ErrFileTooLarge), errors.As(err, &bodyLimit):
		writeTooLarge(w)
	case errors.Is(err, parser.ErrInvalidText):
		writeError(w, 415, "unsupported_format", "Загрузите текстовый файл в кодировке UTF-8.")
	case errors.Is(err, parser.ErrUnsupportedUI):
		writeError(w, 415, "unsupported_format", "Эта версия формата Terraform JSONL не поддерживается.")
	case errors.As(err, &diskError):
		writeError(w, 500, "internal_error", "Не удалось сохранить анализ.")
	case errors.Is(err, errStoreFull):
		writeError(w, 503, "storage_full", "Временное хранилище заполнено. Повторите позже.")
	case errors.Is(err, errStorageLimit):
		writeError(w, 422, "analysis_limit_exceeded", "Превышен лимит анализа.")
	case errors.Is(err, parser.ErrLineTooLong):
		writeError(w, 422, "analysis_limit_exceeded", "Длина строки превышает 1 МиБ.")
	case errors.Is(err, parser.ErrTooManyEvents):
		writeError(w, 422, "analysis_limit_exceeded", "Лог содержит больше 500 000 записей.")
	default:
		writeInvalid(w, "Не удалось прочитать форму. Проверьте, что форма содержит ровно один файл.")
	}
}

func writeTooLarge(w http.ResponseWriter) {
	writeError(w, 413, "file_too_large", "Размер файла превышает 100 МБ.")
}

func writeInvalid(w http.ResponseWriter, message string) {
	writeError(w, 400, "invalid_input", message)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorResponse{Code: code, Message: message, RequestID: id()})
}

func id() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		panic("не удалось сгенерировать случайный идентификатор")
	}
	return hex.EncodeToString(value[:])
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
