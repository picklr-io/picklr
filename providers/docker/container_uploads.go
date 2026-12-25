package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/moby/moby/client"
)

// Upload is a file copied into a container after it is created and before
// it starts.
type Upload struct {
	Path          string `json:"path"`
	Content       string `json:"content"`
	ContentBase64 string `json:"contentBase64"`
	Source        string `json:"source"`
	Mode          int64  `json:"mode"`
}

// data returns the upload's bytes: its content, decoded base64 content, or
// the host file it names (relative paths resolved like bind sources).
func (u Upload) data() ([]byte, error) {
	switch {
	case u.Source != "":
		b, err := os.ReadFile(hostPath(u.Source))
		if err != nil {
			return nil, fmt.Errorf("upload %s: %w", u.Path, err)
		}
		return b, nil
	case u.ContentBase64 != "":
		b, err := base64.StdEncoding.DecodeString(u.ContentBase64)
		if err != nil {
			return nil, fmt.Errorf("upload %s: contentBase64: %w", u.Path, err)
		}
		return b, nil
	default:
		return []byte(u.Content), nil
	}
}

// uploadArchive builds the tar stream CopyToContainer extracts at "/":
// one regular file per upload, at its path below the root.
func uploadArchive(uploads []Upload) (*bytes.Buffer, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	now := time.Now()
	for _, u := range uploads {
		if !strings.HasPrefix(u.Path, "/") {
			return nil, fmt.Errorf("upload path %q must be absolute", u.Path)
		}
		data, err := u.data()
		if err != nil {
			return nil, err
		}
		mode := u.Mode
		if mode == 0 {
			mode = 0o644
		}
		hdr := &tar.Header{
			Typeflag: tar.TypeReg,
			Name:     strings.TrimPrefix(u.Path, "/"),
			Mode:     mode,
			Size:     int64(len(data)),
			ModTime:  now,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, err
		}
		if _, err := tw.Write(data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return &buf, nil
}

// uploadFiles copies the uploads into a created container. Missing parent
// directories are created by the daemon's extraction.
func (p *Provider) uploadFiles(ctx context.Context, id string, uploads []Upload) error {
	if len(uploads) == 0 {
		return nil
	}
	archive, err := uploadArchive(uploads)
	if err != nil {
		return err
	}
	_, err = p.client.CopyToContainer(ctx, id, client.CopyToContainerOptions{
		DestinationPath: "/",
		Content:         archive,
	})
	if err != nil {
		return fmt.Errorf("uploading files: %w", err)
	}
	return nil
}
