package server

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/desktop"
	"github.com/AristarhUcolov/wheel-alignment/internal/vision"
)

// What the camera way of measuring keeps between runs, beside the calibrations
// of the phones: the boards as they came out of this person's printer, and the
// camera they take photographs with. Both are found out once, with a caliper
// and with twenty photographs, and are true until the next printout or the next
// phone.
const (
	boardsFile      = "targets.json"
	photoCameraFile = "photo-camera.json"
)

// boardSet is the printed boards: one for each wheel, and those on the floor.
type boardSet struct {
	Wheels map[string]vision.Target `json:"wheels"`
	Refs   []vision.Target          `json:"refs"`
}

// loadKept reads back what is kept. A file that cannot be read, or boards the
// camera could confuse, leave things as they come with the program.
func (lo *liveOptical) loadKept(dir string) {
	lo.loadCameras(dir)
	if dir == "" {
		return
	}
	lo.mu.Lock()
	defer lo.mu.Unlock()
	if b, err := desktop.ReadFile(filepath.Join(dir, boardsFile)); err == nil {
		var set boardSet
		wheels := map[align.Position]vision.Target{}
		err := json.Unmarshal(b, &set)
		for _, p := range align.AllPositions {
			wheels[p] = set.Wheels[p.String()]
		}
		if err == nil && len(set.Refs) == 0 {
			err = errors.New("no floor boards")
		}
		if err == nil {
			err = checkTargets(wheels, set.Refs)
		}
		if err == nil {
			lo.wheels, lo.refs = wheels, set.Refs
		} else {
			log.Printf("размеры мишеней не прочитаны, беру обычные: %v", err)
		}
	}
	path := filepath.Join(dir, photoCameraFile)
	if cam, err := vision.LoadCamera(path); err == nil {
		lo.photoCam = &cam
		if st, err := os.Stat(path); err == nil {
			lo.photoCamAt = st.ModTime()
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Printf("калибровка камеры для снимков не прочитана: %v", err)
	}
}

// saveBoardsLocked writes the boards down. The caller holds lo.mu.
func (lo *liveOptical) saveBoardsLocked() {
	if lo.dir == "" {
		return
	}
	set := boardSet{Wheels: map[string]vision.Target{}, Refs: lo.refs}
	for p, t := range lo.wheels {
		set.Wheels[p.String()] = t
	}
	if err := writeFile(filepath.Join(lo.dir, boardsFile), set); err != nil {
		log.Printf("размеры мишеней не сохранены: %v", err)
	}
}

// rememberCamera makes cam the camera photographs are taken with from now on.
func (lo *liveOptical) rememberCamera(cam vision.Camera) {
	lo.mu.Lock()
	defer lo.mu.Unlock()
	if lo.photoCam != nil && *lo.photoCam == cam {
		return
	}
	lo.photoCam, lo.photoCamAt = &cam, time.Now()
	if lo.dir == "" {
		return
	}
	if err := writeFile(filepath.Join(lo.dir, photoCameraFile), cam); err != nil {
		log.Printf("калибровка камеры не сохранена: %v", err)
	}
}

// camera is the camera photographs are taken with, if it has been calibrated.
func (lo *liveOptical) camera() (vision.Camera, bool) {
	lo.mu.Lock()
	defer lo.mu.Unlock()
	if lo.photoCam == nil {
		return vision.Camera{}, false
	}
	return *lo.photoCam, true
}

// boards are the printed boards: each wheel's, and those on the floor.
func (lo *liveOptical) boards() (map[align.Position]vision.Target, []vision.Target) {
	lo.mu.Lock()
	defer lo.mu.Unlock()
	wheels := map[align.Position]vision.Target{}
	for p, t := range lo.wheels {
		wheels[p] = t
	}
	return wheels, append([]vision.Target(nil), lo.refs...)
}
