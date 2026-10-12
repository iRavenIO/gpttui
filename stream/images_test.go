package stream

import (
	"math/rand"
	"os"
	"testing"
)

const chartText = "The secret word in the attached file is **PELICAN-42**. <FileCite ref_id=\"turn0file0\" />\n\n" +
	"Here is the Matplotlib line chart of \\(y=x^2\\) for \\(x\\) from 0 to 10, generated using Python. " +
	"The curve starts at \\((0,0)\\) and ends at \\((10,100)\\)."

func TestChartImages(t *testing.T) {
	data, err := os.ReadFile("../testdata/stream-chart.txt")
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(7))
	for _, max := range []int{0, 1, 3, 17, 255, 5000} {
		for round := 0; round < 5; round++ {
			d := New()
			var ups []Update
			for i := 0; i < len(data); {
				n := len(data) - i
				if max > 0 {
					n = min(1+rng.Intn(max), n)
				}
				ups = append(ups, d.Feed(data[i:i+n])...)
				i += n
			}
			u := last(t, ups)
			if u.Text != chartText {
				t.Errorf("max %d: text = %q", max, u.Text)
			}
			want := Image{FileID: "file_000000009a1c8210bf4d4453df8b8d62", W: 790, H: 489}
			if len(u.Images) != 1 || u.Images[0] != want {
				t.Errorf("max %d: images = %+v", max, u.Images)
			}
		}
	}
}

func TestImageOps(t *testing.T) {
	in := `data: {"p":"","o":"add","v":{"message":{"id":"a","author":{"role":"assistant"},"content":{"content_type":"multimodal_text","parts":[{"content_type":"image_asset_pointer","asset_pointer":"file-service://file-abc123","width":10,"height":20}]},"metadata":{}},"conversation_id":"c"}}` + "\n" +
		`data: {"p":"/message/metadata","o":"append","v":{"aggregate_result":{"messages":[{"message_type":"image","image_url":"sediment://file_x1","width":3,"height":4}]}}}` + "\n"
	u := last(t, New().Feed([]byte(in)))
	if len(u.Images) != 2 || u.Images[0].FileID != "file-abc123" || u.Images[1] != (Image{"file_x1", 3, 4}) {
		t.Errorf("images = %+v", u.Images)
	}
}
