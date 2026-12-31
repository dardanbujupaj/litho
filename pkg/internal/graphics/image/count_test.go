package image

import (
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// TestImagesNestedTooDeep pins that counting the images a resource dictionary
// reaches agrees with listing a page's, and fails as it does, rather than count
// short, where forms nest past the depth both walk.
func TestImagesNestedTooDeep(t *testing.T) {
	t.Parallel()
	for _, forms := range []int{2, limits.MaxFormDepthCeiling + 2} {
		objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 10 10] /Resources << /XObject << /X 4 0 R >> >> >>"}
		for range forms {
			objs = append(objs, fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /X %d 0 R >> >> /Length 0 >>\nstream\n\nendstream", len(objs)+2))
		}
		objs = append(objs, "<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /Length 1 >>\nstream\n0\nendstream")
		ctx, doc, page := imagePDF(t, objs)
		images, listErr := ExtractImagesRecursive(ctx, doc, page)
		n, err := CountResourceImages(ctx, doc, page.DrawResources)
		if deep := forms > limits.MaxFormDepthCeiling; (listErr != nil) != deep || (err != nil) != deep || n != len(images) {
			t.Errorf("%d forms deep: listed %d images, %v; counted %d, %v", forms, len(images), listErr, n, err)
		}
		if err == nil && n != 1 {
			t.Errorf("%d forms deep: counted %d images, want 1", forms, n)
		}
	}
}
