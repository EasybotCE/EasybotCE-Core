package api

import (
	"errors"
	"net/http"

	"easybot/internal/application"
)

func (s *server) aiProviderModels(w http.ResponseWriter, r *http.Request) {
	models, err := s.recordService.ListAIProviderModels(r.Context(), r.PathValue("id"))
	if err != nil {
		var upstream *application.AIProviderRequestError
		if errors.As(err, &upstream) {
			writeJSON(w, http.StatusBadGateway, map[string]string{
				"code":    "ai_provider_error",
				"message": upstream.Error(),
			})
			return
		}
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}
