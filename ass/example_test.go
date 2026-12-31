package ass

import "fmt"

// This example draws one frame of a script. newBoxes returns a simple engine for tests.
// Your program connects this package to a font library with its own [Engine].
func ExampleRenderer_Render() {
	script := `[Script Info]
PlayResX: 640
PlayResY: 360
[V4+ Styles]
Style: Default,Box,40,&H00FFFFFF
[Events]
Dialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,Hello
`
	track, err := Parse([]byte(script), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	renderer := NewRenderer(track, newBoxes(), Config{Width: 640, Height: 360})
	for _, milliseconds := range []int64{0, 2000} {
		fmt.Println(milliseconds, "ms:")
		for _, image := range renderer.Render(milliseconds) {
			fmt.Printf("  %dx%d pixels at %d,%d with the color %08X\n", image.Width, image.Height, image.X, image.Y, uint32(image.Color))
		}
	}
	// Output:
	// 0 ms:
	// 2000 ms:
	//   132x32 pixels at 2,326 with the color FFFFFF00
}
