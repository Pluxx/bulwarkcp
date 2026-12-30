package api

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"unicode/utf8"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
)

const (
	chunkSize   = 512 << 10 // the most the agent takes or returns in one call
	maxEditable = 2 << 20
)

var errTooLarge = &Problem{Status: http.StatusRequestEntityTooLarge, Code: "too_large", Message: "This file is too large for the editor. Download it instead."}

// files returns the name of a site whose files may be used.
func (s *Server) files(ctx context.Context, siteID int64) (string, error) {
	site, err := s.site(ctx, siteID, false)
	return site.Name, err
}

// atSite runs what a request asks for in the files of a site.
func atSite[I, O any](ctx context.Context, s *Server, id int64, in I, do func(ctx context.Context, place string, in I) (O, error)) (out O, err error) {
	place, err := s.files(ctx, id)
	if err != nil {
		return out, err
	}
	return do(ctx, place, in)
}

// relPath refuses paths the agent would refuse, before anything is queued or read.
func relPath(field, p string) error {
	if err := validate.FilePath(p); err != nil {
		return badInput(field, "%s is not a path inside the site.", strconv.Quote(p))
	}
	return nil
}

// entryPath is relPath for operations that need a file or folder below the site's folder.
func entryPath(field, p string) error {
	if p == "." {
		return badInput(field, "This is not possible for the site's own folder.")
	}
	return relPath(field, p)
}

func (s *Server) ListFiles(ctx context.Context, in apigen.ListFilesRequestObject) (apigen.ListFilesResponseObject, error) {
	return atSite(ctx, s, in.SiteID, in, s.listFilesIn)
}

func (s *Server) listFilesIn(ctx context.Context, site string, in apigen.ListFilesRequestObject) (apigen.ListFilesResponseObject, error) {
	res, err := s.Agent.FileList(agentCtx(ctx), ops.FileListIn{Site: site, Path: in.Params.Path})
	if err != nil {
		return nil, err
	}
	return apigen.ListFiles200JSONResponse{Truncated: res.Truncated, Entries: mapAll(res.Entries, func(e ops.FileEntry) apigen.FileEntry {
		return apigen.FileEntry{Name: e.Name, Dir: e.Dir, Link: e.Link, Size: e.Size, Mode: e.Mode, Modified: e.Modified}
	})}, nil
}

func (s *Server) SearchFiles(ctx context.Context, in apigen.SearchFilesRequestObject) (apigen.SearchFilesResponseObject, error) {
	return atSite(ctx, s, in.SiteID, in, s.searchFilesIn)
}

func (s *Server) searchFilesIn(ctx context.Context, site string, in apigen.SearchFilesRequestObject) (apigen.SearchFilesResponseObject, error) {
	res, err := s.Agent.FileSearch(agentCtx(ctx), ops.FileSearchIn{Site: site, Path: in.Params.Path, Text: in.Params.Text})
	return apigen.SearchFiles200JSONResponse{Matches: append([]string{}, res.Matches...), Truncated: res.Truncated}, err
}

func (s *Server) ReadFile(ctx context.Context, in apigen.ReadFileRequestObject) (apigen.ReadFileResponseObject, error) {
	return s.readFile(ctx, in.SiteID, in.Params.Path, func(string) error { return nil })
}

// readFile asks check about every part, with the path behind all links.
func (s *Server) readFile(ctx context.Context, siteID int64, name string, check func(string) error) (out apigen.ReadFile200JSONResponse, err error) {
	site, err := s.files(ctx, siteID)
	if err != nil {
		return out, err
	}
	return s.readFileIn(ctx, site, name, check)
}

func (s *Server) readFileIn(ctx context.Context, site, name string, check func(string) error) (out apigen.ReadFile200JSONResponse, err error) {
	var data []byte
	var etag string
	for {
		res, err := s.Agent.FileRead(agentCtx(ctx), ops.FileReadIn{Site: site, Path: name, Offset: int64(len(data)), Length: chunkSize})
		if err != nil {
			return out, err
		}
		if err := check(res.Path); err != nil {
			return out, err
		}
		if res.Size > maxEditable {
			return out, errTooLarge
		}
		if etag != "" && res.ETag != etag {
			return out, problem(http.StatusConflict, "conflict", "The file changed while it was read. Open it again.")
		}
		etag, data = res.ETag, append(data, res.Data...)
		if len(res.Data) == 0 || int64(len(data)) >= res.Size {
			break
		}
	}
	out = apigen.ReadFile200JSONResponse{Etag: etag, Size: int64(len(data)), Binary: !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0}
	if !out.Binary {
		out.Text = string(data)
	}
	return out, nil
}

func (s *Server) WriteFile(ctx context.Context, in apigen.WriteFileRequestObject) (apigen.WriteFileResponseObject, error) {
	return atSite(ctx, s, in.SiteID, in, s.writeFileIn)
}

func (s *Server) writeFileIn(ctx context.Context, site string, in apigen.WriteFileRequestObject) (apigen.WriteFileResponseObject, error) {
	if err := entryPath("path", in.Body.Path); err != nil {
		return nil, err
	}
	data := []byte(in.Body.Text)
	if len(data) > maxEditable {
		return nil, errTooLarge
	}
	note(ctx, "path", in.Body.Path)
	for offset := 0; ; offset += chunkSize {
		end := min(offset+chunkSize, len(data))
		final := end == len(data)
		res, err := s.Agent.FileWrite(agentCtx(ctx), ops.FileWriteIn{
			Site: site, Path: in.Body.Path, Offset: int64(offset), Final: final, ETag: deref(in.Body.Etag), Data: data[offset:end],
		})
		if err != nil {
			return nil, err
		}
		if final {
			return apigen.WriteFile200JSONResponse{Etag: res.ETag}, nil
		}
	}
}

// UploadFile passes the body on in pieces, so memory stays flat whatever the size of the request.
func (s *Server) UploadFile(ctx context.Context, in apigen.UploadFileRequestObject) (apigen.UploadFileResponseObject, error) {
	return atSite(ctx, s, in.SiteID, in, s.uploadFileIn)
}

func (s *Server) uploadFileIn(ctx context.Context, site string, in apigen.UploadFileRequestObject) (apigen.UploadFileResponseObject, error) {
	p := in.Params
	if err := entryPath("path", p.Path); err != nil {
		return nil, err
	}
	if p.Offset < 0 {
		return nil, badInput("offset", "The offset must not be negative.")
	}
	note(ctx, "path", p.Path)
	// Later chunks continue an upload that was let in, so only the first one asks.
	if p.Offset == 0 && !deref(p.Overwrite) {
		if err := s.newFile(ctx, site, p.Path); err != nil {
			return nil, err
		}
	}
	customer := who(ctx).Customer
	err := eachPiece(in.Body, p.Offset, func(offset int64, data []byte, last bool) error {
		if customer != nil && last { // what was uploaded before counts only once it is measured
			if err := s.hasStorage(ctx, customer, offset+int64(len(data))); err != nil {
				return err
			}
		}
		_, err := s.Agent.FileWrite(agentCtx(ctx), ops.FileWriteIn{
			Site: site, Path: p.Path, Offset: offset, Final: last && p.Final, Exclusive: !deref(p.Overwrite), Data: data,
		})
		if ops.ErrorCode(err) == "conflict" && !deref(p.Overwrite) { // maybe somebody made the file meanwhile
			return cmp.Or(s.newFile(ctx, site, p.Path), err)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return apigen.UploadFile204Response{}, nil
}

// eachPiece cuts a request into what the agent takes in one call.
func eachPiece(from io.Reader, offset int64, send func(offset int64, data []byte, last bool) error) error {
	body := bufio.NewReaderSize(from, 4096)
	buf := make([]byte, chunkSize)
	for {
		n, err := io.ReadFull(body, buf)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return uploadError(err)
		}
		_, peek := body.Peek(1)
		if peek != nil && !errors.Is(peek, io.EOF) {
			return uploadError(peek)
		}
		last := errors.Is(peek, io.EOF)
		if err := send(offset, buf[:n], last); err != nil || last {
			return err
		}
		offset += int64(n)
	}
}

// newFile refuses a path that holds a file already.
func (s *Server) newFile(ctx context.Context, site, p string) error {
	_, err := s.Agent.FileRead(agentCtx(ctx), ops.FileReadIn{Site: site, Path: p, Length: 1})
	switch {
	case err == nil:
		return problem(http.StatusConflict, "exists", "A file with this name exists already.")
	case ops.ErrorCode(err) == "not_found":
		return nil
	}
	return err
}

func uploadError(err error) error {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return problem(http.StatusRequestEntityTooLarge, "too_large", "Send the file in smaller pieces.")
	}
	return problem(http.StatusBadRequest, "invalid", "The upload was interrupted. Try again.")
}

// newDownload reads the first piece before the headers go out, so that errors still reach the user as such.
func newDownload(read func(offset int64) (ops.FileReadOut, error)) (*download, error) {
	first, err := read(0)
	if err != nil {
		return nil, err
	}
	return &download{read: read, offset: int64(len(first.Data)), etag: first.ETag, size: first.Size, buffer: first.Data}, nil
}

// download reads a file from the agent piece by piece while it is sent.
type download struct {
	read   func(offset int64) (ops.FileReadOut, error)
	offset int64
	etag   string
	size   int64
	buffer []byte
}

func (d *download) Read(p []byte) (int, error) {
	if len(d.buffer) == 0 {
		if d.offset >= d.size {
			return 0, io.EOF
		}
		res, err := d.read(d.offset)
		if err != nil {
			return 0, err
		}
		if res.ETag != d.etag || len(res.Data) == 0 {
			return 0, errors.New("the file changed during the download")
		}
		d.buffer, d.offset = res.Data, d.offset+int64(len(res.Data))
	}
	n := copy(p, d.buffer)
	d.buffer = d.buffer[n:]
	return n, nil
}

// attachment sends a user's file so that no browser shows it on the panel's origin.
type attachment struct {
	name string
	body *download
}

func (a attachment) VisitDownloadFileResponse(w http.ResponseWriter) error { return a.send(w) }

func (a attachment) VisitWorkspaceDownloadFileResponse(w http.ResponseWriter) error { return a.send(w) }

func (a attachment) VisitDownloadDumpResponse(w http.ResponseWriter) error { return a.send(w) }

func (a attachment) VisitDownloadBackupResponse(w http.ResponseWriter) error { return a.send(w) }

func (a attachment) VisitDownloadSavegameResponse(w http.ResponseWriter) error { return a.send(w) }

func (a attachment) send(w http.ResponseWriter) error {
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": a.name})
	if disposition == "" {
		disposition = "attachment"
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", disposition)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Length", strconv.FormatInt(a.body.size, 10))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, a.body); err != nil {
		panic(http.ErrAbortHandler) // cut the connection; an error message must not end up inside the file
	}
	return nil
}

func (s *Server) DownloadFile(ctx context.Context, in apigen.DownloadFileRequestObject) (apigen.DownloadFileResponseObject, error) {
	return atSite(ctx, s, in.SiteID, in, s.downloadFileIn)
}

func (s *Server) downloadFileIn(ctx context.Context, site string, in apigen.DownloadFileRequestObject) (apigen.DownloadFileResponseObject, error) {
	body, err := newDownload(func(offset int64) (ops.FileReadOut, error) {
		return s.Agent.FileRead(agentCtx(ctx), ops.FileReadIn{Site: site, Path: in.Params.Path, Offset: offset, Length: chunkSize})
	})
	if err != nil {
		return nil, err
	}
	return attachment{name: path.Base(in.Params.Path), body: body}, nil
}

func (s *Server) MakeFolder(ctx context.Context, in apigen.MakeFolderRequestObject) (apigen.MakeFolderResponseObject, error) {
	return atSite(ctx, s, in.SiteID, in, s.makeFolderIn)
}

func (s *Server) makeFolderIn(ctx context.Context, site string, in apigen.MakeFolderRequestObject) (apigen.MakeFolderResponseObject, error) {
	note(ctx, "path", in.Body.Path)
	_, err := s.Agent.FileMkdir(agentCtx(ctx), ops.FileMkdirIn{Site: site, Path: in.Body.Path})
	return apigen.MakeFolder204Response{}, err
}

func (s *Server) RenameFile(ctx context.Context, in apigen.RenameFileRequestObject) (apigen.RenameFileResponseObject, error) {
	return atSite(ctx, s, in.SiteID, in, s.renameFileIn)
}

func (s *Server) renameFileIn(ctx context.Context, site string, in apigen.RenameFileRequestObject) (apigen.RenameFileResponseObject, error) {
	if err := errors.Join(entryPath("from", in.Body.From), entryPath("to", in.Body.To)); err != nil {
		return nil, err
	}
	note(ctx, "from", in.Body.From)
	note(ctx, "to", in.Body.To)
	_, err := s.Agent.FileRename(agentCtx(ctx), ops.FileRenameIn{Site: site, From: in.Body.From, To: in.Body.To, Overwrite: deref(in.Body.Overwrite)})
	return apigen.RenameFile204Response{}, err
}

func (s *Server) DeleteFile(ctx context.Context, in apigen.DeleteFileRequestObject) (apigen.DeleteFileResponseObject, error) {
	site, err := s.files(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	if err := entryPath("path", in.Body.Path); err != nil {
		return nil, err
	}
	note(ctx, "path", in.Body.Path)
	_, err = s.Agent.FileDelete(agentCtx(ctx), ops.FileDeleteIn{Site: site, Path: in.Body.Path})
	return apigen.DeleteFile204Response{}, err
}

func (s *Server) ChmodFile(ctx context.Context, in apigen.ChmodFileRequestObject) (apigen.ChmodFileResponseObject, error) {
	return atSite(ctx, s, in.SiteID, in, s.chmodFileIn)
}

func (s *Server) chmodFileIn(ctx context.Context, site string, in apigen.ChmodFileRequestObject) (apigen.ChmodFileResponseObject, error) {
	if err := entryPath("path", in.Body.Path); err != nil {
		return nil, err
	}
	if err := validate.FileMode(in.Body.Mode); err != nil {
		return nil, badInput("mode", "Use three octal digits, such as 644.")
	}
	note(ctx, "path", in.Body.Path)
	note(ctx, "mode", in.Body.Mode)
	_, err := s.Agent.FileChmod(agentCtx(ctx), ops.FileChmodIn{Site: site, Path: in.Body.Path, Mode: in.Body.Mode})
	return apigen.ChmodFile204Response{}, err
}

// fileJob enqueues work on a file or folder that may take long.
func (s *Server) fileJob(ctx context.Context, siteID int64, kind, title, p string, names ...string) (apigen.JobRef, error) {
	site, err := s.site(ctx, siteID, false)
	if err != nil {
		return apigen.JobRef{}, err
	}
	if err := relPath("path", p); err != nil {
		return apigen.JobRef{}, err
	}
	note(ctx, "path", p)
	return s.enqueue(ctx, jobs.Spec{Kind: kind, Title: title + " " + site.Name, Lock: jobs.SiteLock(siteID), SiteID: &siteID,
		Args: jobs.FileArgs{SiteID: siteID, Path: p, Names: names}})
}

// archiveArgs checks what is to be packed.
func archiveArgs(ctx context.Context, in apigen.ArchiveInput) (jobs.FileArgs, error) {
	args := jobs.FileArgs{Path: in.Path, Names: deref(in.Names)}
	if err := relPath("path", args.Path); err != nil {
		return args, err
	}
	note(ctx, "path", args.Path)
	if len(args.Names) > 0 {
		if err := entryNames(args.Names); err != nil {
			return args, err
		}
		note(ctx, "names", args.Names)
	}
	return args, nil
}

func (s *Server) ArchiveFiles(ctx context.Context, in apigen.ArchiveFilesRequestObject) (apigen.ArchiveFilesResponseObject, error) {
	args, err := archiveArgs(ctx, *in.Body)
	if err != nil {
		return nil, err
	}
	ref, err := s.fileJob(ctx, in.SiteID, "file.archive", "Pack files in", args.Path, args.Names...)
	return apigen.ArchiveFiles202JSONResponse(ref), err
}

func (s *Server) ExtractFile(ctx context.Context, in apigen.ExtractFileRequestObject) (apigen.ExtractFileResponseObject, error) {
	ref, err := s.fileJob(ctx, in.SiteID, "file.extract", "Unpack a zip in", in.Body.Path)
	return apigen.ExtractFile202JSONResponse(ref), err
}
