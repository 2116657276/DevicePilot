package httpadapter

import (
	"errors"
	"io"
	"net/http"
	"os"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
)

type uploadForm struct {
	*application.StagedUpload
	name, media, manifest string
}

func readUpload(w http.ResponseWriter, r *http.Request, limit, manifestLimit int64, message string) (uploadForm, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, limit+manifestLimit+multipartRequestOverheadBytes)
	var form uploadForm
	fail := func(err error) (uploadForm, bool) {
		if form.StagedUpload != nil {
			form.Close()
		}
		var large *application.UploadLimitError
		var disk *os.PathError
		if errors.As(err, &large) || isRequestBodyTooLarge(err) {
			writePayloadTooLarge(w, r, message)
		} else if errors.As(err, &disk) {
			writeAppError(w, r, domain.ErrDependency)
		} else {
			writeAppError(w, r, domain.ErrValidation)
		}
		return uploadForm{}, false
	}
	parts, err := r.MultipartReader()
	if err != nil {
		return fail(err)
	}
	for n := 0; ; n++ {
		p, err := parts.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fail(err)
		}
		if n >= 1000 {
			return fail(domain.ErrValidation)
		}
		switch {
		case p.FormName() == "file" && p.FileName() != "" && form.StagedUpload == nil:
			form.name, form.media = p.FileName(), p.Header.Get("Content-Type")
			form.StagedUpload, err = application.StageUpload(p, limit)
			if err != nil {
				return fail(err)
			}
		case p.FormName() == "manifest" && manifestLimit > 0 && p.FileName() == "" && form.manifest == "":
			data, err := io.ReadAll(io.LimitReader(p, manifestLimit+1))
			if err != nil {
				return fail(err)
			}
			if int64(len(data)) > manifestLimit {
				return fail(domain.ErrValidation)
			}
			form.manifest = string(data)
		}
	}
	if form.StagedUpload == nil {
		return fail(domain.ErrValidation)
	}
	return form, true
}
