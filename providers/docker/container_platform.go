package docker

import (
	"context"
	"strings"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// samePlatform reports whether an image's OS, architecture and variant are
// the wanted platform's. A platform without a variant matches any variant.
func samePlatform(want ocispec.Platform, os, arch, variant string) bool {
	return want.OS == os && want.Architecture == arch && (want.Variant == "" || want.Variant == variant)
}

// livePlatform records the platform of the container's image, read from the
// image itself (a container records only its OS). A failed lookup leaves it
// out, so it isn't compared.
func (p *Provider) livePlatform(ctx context.Context, live map[string]any, imageID string) {
	img, err := p.client.ImageInspect(ctx, imageID)
	if err != nil || img.Os == "" {
		return
	}
	live["platform"] = strings.Join(append([]string{img.Os, img.Architecture}, nonEmpty(img.Variant)...), "/")
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

// matchPlatform returns the recorded platform when the live one is the same
// (a recorded platform without a variant matches any variant), otherwise the
// live one, which shows as drift.
func matchPlatform(recorded, live any) any {
	r, _ := recorded.(string)
	l, _ := live.(string)
	want, err := parsePlatform(r)
	if err != nil {
		return live
	}
	parts := strings.SplitN(l, "/", 3)
	if len(parts) < 2 {
		return live
	}
	variant := ""
	if len(parts) == 3 {
		variant = parts[2]
	}
	if samePlatform(want, parts[0], parts[1], variant) {
		return recorded
	}
	return live
}

// recordsPlatform reports whether recorded inputs set a platform, so Read
// inspects the container's image only when there is one to compare.
func recordsPlatform(inputsJSON []byte) bool {
	return strings.Contains(string(inputsJSON), `"platform"`)
}
