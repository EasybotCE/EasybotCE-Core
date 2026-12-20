package api

import "net/http"

func (s *server) browserDownload(w http.ResponseWriter, r *http.Request) {
	d := s.managers.Download
	if d == nil {
		managerUnavailable(w, "browser download")
		return
	}
	switch r.Method {
	case http.MethodPost:
		var request struct {
			Repair bool `json:"repair"`
		}
		if r.ContentLength > 0 && !decode(w, r, &request) {
			return
		}
		if request.Repair {
			if s.renderer == nil {
				writeJSON(w, http.StatusConflict, map[string]string{"message": "managed Chromium repair requires a runtime probe"})
				return
			}
			status := s.renderer.Probe(r.Context())
			if status.Source != "managed" || status.Available {
				writeJSON(w, http.StatusConflict, map[string]string{"message": "repair is allowed only for an unavailable managed Chromium installation"})
				return
			}
		}
		if err := d.StartRepair(request.Repair); err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"message": err.Error()})
			return
		}
	case http.MethodDelete:
		d.Cancel()
	}
	writeJSON(w, http.StatusOK, d.Status())
}
