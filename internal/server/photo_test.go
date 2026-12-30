package server_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
	"github.com/AristarhUcolov/wheel-alignment/internal/server"
	"github.com/AristarhUcolov/wheel-alignment/internal/simulate"
	"github.com/AristarhUcolov/wheel-alignment/internal/vision"
)

// smallCamera is quick to render for and still sees a board a metre away.
var smallCamera = vision.Camera{Width: 640, Height: 360, Fx: 490, Fy: 490, Cx: 321, Cy: 181, Calibrated: true, CalibrationRMSPx: 0.1}

// asPhone turns a rendered picture into the file a phone would write: a JPEG
// with a note beside it of how to turn it for looking at.
func asPhone(t *testing.T, picture []byte, orientation uint16) []byte {
	t.Helper()
	img, _, err := image.Decode(bytes.NewReader(picture))
	if err != nil {
		t.Fatal(err)
	}
	var j bytes.Buffer
	if err := jpeg.Encode(&j, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	exif := []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01")
	exif = binary.BigEndian.AppendUint16(exif, orientation)
	exif = append(exif, 0, 0, 0, 0, 0, 0)
	out := binary.BigEndian.AppendUint16([]byte{0xFF, 0xD8, 0xFF, 0xE1}, uint16(len(exif)+2))
	return append(append(out, exif...), j.Bytes()[2:]...)
}

// wheelPhotos is a wheel photographed from the side by a level camera while it
// is turned. roll is how the phone was held: 0 as it was calibrated, 180 the
// other way up, 90 upright.
func wheelPhotos(t *testing.T, tg vision.Target, camber, roll float64) [][]byte {
	t.Helper()
	rng := rand.New(rand.NewSource(int64(203 + roll)))
	wheel := simulate.WheelSpec{Camber: align.Deg(camber), Toe: align.Deg(0.15), Center: geom.V(0, 760, 315)}
	axis := wheel.SpinAxis(align.FL)
	eye := geom.V(-300, 1700, 315)
	fwd := wheel.Center.Sub(eye)
	fwd = geom.V(fwd.X, fwd.Y, 0).Unit()
	right, down := fwd.Cross(geom.V(0, 0, 1)).Unit(), geom.V(0, 0, -1)
	turn := geom.Rodrigues(fwd, geom.Rad(roll))
	r := geom.FromRows(turn.MulVec(right), turn.MulVec(down), fwd)
	toCam := geom.Pose{R: r, T: r.MulVec(eye).Neg()}
	mount := geom.Rodrigues(axis.Any(), geom.Rad(2)).Mul(geom.RotationBetween(geom.V(0, 0, 1), axis))
	var out [][]byte
	for _, ang := range []float64{0, 55, 110, 170} {
		pose := geom.Pose{R: geom.Rodrigues(axis, geom.Rad(ang)).Mul(mount), T: wheel.Center.Add(axis.Scale(90))}
		out = append(out, renderScenePNGSuper(t, smallCamera, []sceneBoard{{tg, toCam.Mul(pose)}}, 0.004, rng, 3))
	}
	return out
}

func asUploads(files [][]byte) []upload {
	var ups []upload
	for i, b := range files {
		ups = append(ups, upload{name: "IMG_" + strconv.Itoa(i) + ".jpg", data: b})
	}
	return ups
}

type camberResp struct {
	Camber float64 `json:"camber_deg"`
	Error  string  `json:"error"`
}

func postCamber(t *testing.T, srv *server.Server, fields map[string]string, ups []upload) (int, camberResp) {
	t.Helper()
	fields["position"] = "FL"
	rec := postMultipart(t, srv, "/api/optical/camber", fields, map[string][]upload{"images": ups})
	return rec.Code, decode[camberResp](t, rec)
}

func cameraField(c vision.Camera) map[string]string {
	b, _ := json.Marshal(c)
	return map[string]string{"camera_json": string(b), "cols": "9", "rows": "6", "square_mm": "30"}
}

// TestPhotoHeldEitherWay: a phone laid on its other side, or stood upright, puts
// the same wheel into the file upside down or lying. The camber must not follow:
// read by the pixels alone it came out with the opposite sign.
func TestPhotoHeldEitherWay(t *testing.T) {
	const camber = -1.1
	tg := vision.Target{Cols: 9, Rows: 6, SquareMM: 30}
	srv := testServer(t)
	for _, x := range []struct {
		roll        float64
		orientation uint16
	}{{0, 1}, {180, 3}, {90, 6}, {-90, 8}} {
		var files [][]byte
		for _, b := range wheelPhotos(t, tg, camber, x.roll) {
			files = append(files, asPhone(t, b, x.orientation))
		}
		code, got := postCamber(t, srv, cameraField(smallCamera), asUploads(files))
		t.Logf("held at %v°: camber %+.2f° (true %+.2f°) %s", x.roll, got.Camber, camber, got.Error)
		if code != http.StatusOK || !near(got.Camber, camber, 0.15) {
			t.Errorf("held at %v°: %d, camber %+.2f°, want %+.2f°", x.roll, code, got.Camber, camber)
		}
		if x.roll == 180 {
			// One photograph of the series taken the other way up.
			mixed := asUploads(files)
			mixed[2].data = asPhone(t, wheelPhotos(t, tg, camber, 0)[2], 1)
			if code, got := postCamber(t, srv, cameraField(smallCamera), mixed); code != http.StatusUnprocessableEntity || !strings.Contains(got.Error, "IMG_2") {
				t.Errorf("a phone turned over between photographs: %d %s", code, got.Error)
			}
		}
	}
	// A note that is not true gives a camber no wheel has: said, not shown.
	var lying [][]byte
	for _, b := range wheelPhotos(t, tg, camber, 90) {
		lying = append(lying, asPhone(t, b, 1))
	}
	if code, got := postCamber(t, srv, cameraField(smallCamera), asUploads(lying)); code != http.StatusUnprocessableEntity || got.Error == "" {
		t.Errorf("a camera on its side: %d, camber %.1f°, %q", code, got.Camber, got.Error)
	}
}

// TestPhotosOfAnotherSize: a messenger shrinks pictures, and the calibration no
// longer means anything for them.
func TestPhotosOfAnotherSize(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 320, 180))); err != nil {
		t.Fatal(err)
	}
	ups := asUploads([][]byte{b.Bytes(), b.Bytes(), b.Bytes()})
	srv := testServer(t)
	code, got := postCamber(t, srv, cameraField(smallCamera), ups)
	if code != http.StatusUnprocessableEntity || !strings.Contains(got.Error, "320×180") || !strings.Contains(got.Error, "640×360") {
		t.Errorf("camber: %d %s", code, got.Error)
	}
	files := map[string][]upload{"images_link": ups}
	for _, p := range align.AllPositions {
		files["images_"+p.String()] = ups
	}
	rec := postMultipart(t, srv, "/api/optical/align", cameraField(smallCamera), files)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "320×180") {
		t.Errorf("the whole car: %d %s", rec.Code, rec.Body.String())
	}
}

// TestCameraAndBoardsAreKept: the camera is calibrated once and the boards are
// measured with a caliper once; both are there after a restart, and neither has
// to be named again to measure a wheel.
func TestCameraAndBoardsAreKept(t *testing.T) {
	dir := t.TempDir()
	srv := testServer(t)
	srv.SetDataDir(dir)
	if code, got := postCamber(t, srv, map[string]string{}, asUploads([][]byte{{1}, {2}, {3}})); code != http.StatusBadRequest || !strings.Contains(got.Error, "camera.json") {
		t.Errorf("no camera yet: %d %s", code, got.Error)
	}

	// The printer made the squares 25.4 mm instead of 24.
	board := vision.Target{Cols: 9, Rows: 6, SquareMM: 25.4}
	st := mustSend[server.LiveOpticalState](t, srv, "/api/optical/live", map[string]any{"wheel_targets": map[string]any{
		"FL": board, "FR": server.DefaultWheelTargets[align.FR],
		"RL": vision.Target{Cols: 11, Rows: 4, SquareMM: 22}, "RR": server.DefaultWheelTargets[align.RR]}})
	if !st.Distinct || st.PhotoCamera != nil {
		t.Fatalf("the boards: %+v", st)
	}

	const camber = 0.8
	ups := asUploads(wheelPhotos(t, board, camber, 0))
	camFile, _ := json.Marshal(smallCamera)
	rec := postMultipart(t, srv, "/api/optical/camber", map[string]string{"position": "FL"},
		map[string][]upload{"images": ups, "camera": {{name: "camera.json", data: camFile}}})
	if got := decode[camberResp](t, rec); rec.Code != http.StatusOK || !near(got.Camber, camber, 0.15) {
		t.Fatalf("with the camera's file and the wheel's own board: %d, %+v", rec.Code, got)
	}

	srv = reopen(t, srv, dir)
	st = decode[server.LiveOpticalState](t, get(t, srv, "/api/optical/live"))
	if st.WheelTargets["FL"].SquareMM != 25.4 || st.WheelTargets["RL"].Cols != 11 || len(st.Refs) != 2 {
		t.Errorf("the boards after a restart: %+v", st.WheelTargets)
	}
	if st.PhotoCamera == nil || st.PhotoCamera.Size != "640×360" || st.PhotoCamera.At.IsZero() {
		t.Errorf("the camera after a restart: %+v", st.PhotoCamera)
	}
	if code, got := postCamber(t, srv, map[string]string{}, ups); code != http.StatusOK || !near(got.Camber, camber, 0.15) {
		t.Errorf("photographs alone: %d, %+v", code, got)
	}

	// Another camera's file, chosen on the screen, takes its place at once; a
	// file that is not a calibration changes nothing.
	if rec := sendJSON(t, srv, "/api/optical/live", map[string]any{"photo_camera": map[string]any{"name": "vehicle"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("not a calibration: %d", rec.Code)
	}
	if st = decode[server.LiveOpticalState](t, get(t, srv, "/api/optical/live")); st.PhotoCamera == nil || st.PhotoCamera.Size != "640×360" {
		t.Errorf("after a wrong file: %+v", st.PhotoCamera)
	}
	other := smallCamera
	other.Width, other.Height, other.Cx, other.Cy = 1280, 720, 640, 360
	if st = mustSend[server.LiveOpticalState](t, srv, "/api/optical/live", map[string]any{"photo_camera": other}); st.PhotoCamera == nil || st.PhotoCamera.Size != "1280×720" {
		t.Errorf("another camera: %+v", st.PhotoCamera)
	}
}

// TestBoardWithAGap: a board described without its square must not be measured
// against squares the program makes up.
func TestBoardWithAGap(t *testing.T) {
	srv := testServer(t)
	for _, gap := range []string{"cols", "rows", "square_mm"} {
		fields := cameraField(smallCamera)
		fields[gap] = ""
		if code, got := postCamber(t, srv, fields, asUploads([][]byte{{1}, {2}, {3}})); code != http.StatusBadRequest || got.Error == "" {
			t.Errorf("without %s: %d %q", gap, code, got.Error)
		}
	}
}

// TestUnreadablePhotoIsNamed: which file it was, and what is the matter with it.
func TestUnreadablePhotoIsNamed(t *testing.T) {
	heic := []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00")
	ups := []upload{{"IMG_3.HEIC", heic}, {"IMG_1.jpg", []byte("torn")}, {"IMG_2.HEIC", heic}}
	fields := cameraField(smallCamera)
	fields["position"] = "FL"
	rec := postMultipart(t, testServer(t), "/api/optical/camber", fields, map[string][]upload{"images": ups})
	got := decode[struct{ Frames []vision.FrameResult }](t, rec)
	if rec.Code != http.StatusUnprocessableEntity || len(got.Frames) != 3 {
		t.Fatalf("%d, %+v", rec.Code, got)
	}
	for i, want := range []string{"IMG_1.jpg", "IMG_2.HEIC", "IMG_3.HEIC"} {
		f := got.Frames[i]
		if f.Name != want || f.OK || f.Error == "" || strings.Contains(f.Error, "HEIC") != strings.HasSuffix(want, "HEIC") {
			t.Errorf("photograph %d: %+v, want %s", i+1, f, want)
		}
	}
}
