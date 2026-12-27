package lcms

import "testing"

var (
	benchLab   CIELab
	benchXYZ   CIEXYZ
	benchFloat float64
	benchWord  [3]uint16
)

func BenchmarkXYZ2Lab(b *testing.B) {
	xyz := CIEXYZ{X: 0.3, Y: 0.4, Z: 0.5}
	for i := 0; i < b.N; i++ {
		benchLab = XYZ2Lab(nil, xyz)
	}
}

func BenchmarkLab2XYZ(b *testing.B) {
	lab := CIELab{L: 50, A: 20, B: -30}
	for i := 0; i < b.N; i++ {
		benchXYZ = Lab2XYZ(nil, lab)
	}
}

func BenchmarkDeltaE2000(b *testing.B) {
	lab1 := CIELab{L: 50, A: 2.6772, B: -79.7751}
	lab2 := CIELab{L: 50, A: 0, B: -82.7485}
	for i := 0; i < b.N; i++ {
		benchFloat = CIE2000DeltaE(lab1, lab2, 1, 1, 1)
	}
}

func BenchmarkFloat2LabEncoded(b *testing.B) {
	lab := CIELab{L: 50, A: 20, B: -30}
	for i := 0; i < b.N; i++ {
		benchWord = Float2LabEncoded(lab)
	}
}
