package webui

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"xboost/internal/app"
)

const settingsBodyLimit = 8 * 1024

func (s *Server) RegisterSettings() {
	s.api.HandleFunc("GET /api/v1/settings", s.readSettings)
	s.api.HandleFunc("PUT /api/v1/settings", s.updateSettings)
}

func (s *Server) readSettings(w http.ResponseWriter, _ *http.Request) {
	cfg, rev, err := s.app.ReadMappingConfig()
	if err != nil {
		writeAPIError(w, 503, "config_unavailable")
		return
	}
	w.Header().Set("ETag", `"`+rev+`"`)
	writeJSON(w, cfg)
}

func (s *Server) updateSettings(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Values("Origin")
	if len(origin) != 1 || origin[0] != s.origin {
		writeAPIError(w, 403, "forbidden_origin")
		return
	}
	match := r.Header.Values("If-Match")
	if len(match) == 0 {
		writeAPIError(w, 428, "missing_revision")
		return
	}
	if len(match) != 1 || !validRevision(match[0]) {
		writeAPIError(w, 400, "invalid_config")
		return
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		writeAPIError(w, 415, "unsupported_media_type")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, settingsBodyLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeAPIError(w, 413, "body_too_large")
		} else {
			writeAPIError(w, 400, "invalid_config")
		}
		return
	}
	next, err := decodeSettings(data)
	if err != nil {
		writeAPIError(w, 400, "invalid_config")
		return
	}
	rev, err := s.app.UpdateMappingConfig(next, match[0][1:65])
	switch {
	case errors.Is(err, app.ErrInvalidMappingConfig):
		writeAPIError(w, 400, "invalid_config")
	case errors.Is(err, app.ErrConfigConflict):
		writeAPIError(w, 409, "config_conflict")
	case err != nil:
		writeAPIError(w, 503, "config_unavailable")
	default:
		w.Header().Set("ETag", `"`+rev+`"`)
		w.WriteHeader(http.StatusNoContent)
	}
}

func validRevision(tag string) bool {
	if len(tag) != 66 || tag[0] != '"' || tag[65] != '"' {
		return false
	}
	inner := tag[1:65]
	_, err := hex.DecodeString(inner)
	return err == nil && strings.ToLower(inner) == inner
}

func writeAPIError(w http.ResponseWriter, code int, kind string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	writeJSON(w, map[string]string{"error": kind})
}

func decodeSettings(data []byte) (app.MappingConfig, error) {
	fields, err := readJSONObject(data)
	if err != nil || len(fields) != 4 {
		return app.MappingConfig{}, app.ErrInvalidMappingConfig
	}
	service, err := readJSONObject(fields["service_ips"])
	if err != nil {
		return app.MappingConfig{}, err
	}
	next := app.MappingConfig{ServiceIPs: make(map[string]string, len(service))}
	for key, raw := range service {
		var ip *string
		if json.Unmarshal(raw, &ip) != nil || ip == nil {
			return app.MappingConfig{}, app.ErrInvalidMappingConfig
		}
		next.ServiceIPs[key] = *ip
	}
	var akamai *string
	var srv, ipv6 *bool
	if json.Unmarshal(fields["akamai_cdn_ip"], &akamai) != nil || akamai == nil ||
		json.Unmarshal(fields["srv_block"], &srv) != nil || srv == nil ||
		json.Unmarshal(fields["ipv6_domain_filter"], &ipv6) != nil || ipv6 == nil {
		return app.MappingConfig{}, app.ErrInvalidMappingConfig
	}
	next.AkamaiCDNIP = *akamai
	next.SRVBlock = *srv
	next.IPv6DomainFilter = *ipv6
	return next, nil
}

func readJSONObject(data []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return nil, app.ErrInvalidMappingConfig
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, app.ErrInvalidMappingConfig
		}
		name := token.(string)
		if _, ok := fields[name]; ok {
			return nil, app.ErrInvalidMappingConfig
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return nil, app.ErrInvalidMappingConfig
		}
		fields[name] = value
	}
	if token, err := dec.Token(); err != nil || token != json.Delim('}') {
		return nil, app.ErrInvalidMappingConfig
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, app.ErrInvalidMappingConfig
	}
	return fields, nil
}
