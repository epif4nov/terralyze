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

func NewHandler() http.Handler {
	mux := http.NewServeMux()
	store := newStore()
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
	builder, err := newBuilder()
	if err != nil {
		writeError(w, 500, "internal_error", "Не удалось создать анализ.")
		return
	}
	committed := false
	defer func() {
		builder.file.Close()
		if !committed {
			os.Remove(builder.file.Name())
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

	if err := builder.flush(); err != nil {
		writeInputError(w, err)
		return
	}
	if err := builder.file.Close(); err != nil {
		writeError(w, 500, "internal_error", "Не удалось сохранить анализ.")
		return
	}
	analysisID := id()
	expires := time.Now().UTC().Add(15 * time.Minute)
	store.put(analysisID, &session{expires: expires, path: builder.file.Name(), ops: builder.ops})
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
	switch {
	case errors.Is(err, parser.ErrFileTooLarge), errors.As(err, &bodyLimit):
		writeTooLarge(w)
	case errors.Is(err, parser.ErrInvalidText):
		writeError(w, 415, "unsupported_format", "Загрузите текстовый файл в кодировке UTF-8.")
	case errors.Is(err, parser.ErrUnsupportedUI):
		writeError(w, 415, "unsupported_format", "Эта версия формата Terraform JSONL не поддерживается.")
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
