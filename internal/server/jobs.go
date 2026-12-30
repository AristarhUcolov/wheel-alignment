package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/specs"
)

// The journal: every job that made way for another car, one file each, in the
// same form as the current one. It is there for the car that comes back in a
// year, for the customer who has lost the sheet, and for the person who pressed
// "new car" a minute too early. Nothing in it leaves this computer.

const jobsDir = "jobs"

// maxJobsListed is how many jobs the journal shows, the latest first.
const maxJobsListed = 500

var jobIDRe = regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{4}$`)

func newJobID(t time.Time) string {
	b := make([]byte, 2)
	_, _ = rand.Read(b)
	return t.Format("20060102-150405") + "-" + hex.EncodeToString(b)
}

func (s *Server) jobPath(id string) string {
	if s.dataPath == "" || !jobIDRe.MatchString(id) {
		return ""
	}
	return filepath.Join(s.dataPath, jobsDir, id+".json")
}

// archiveLocked puts the current job into the journal if there is anything in
// it to come back for, and returns its id there. The caller holds s.sess.mu.
func (s *Server) archiveLocked() (id string, err error) {
	j := s.jobLocked()
	path := s.jobPath(j.ID)
	if !j.worth() || path == "" {
		return "", nil
	}
	if err := writeFile(path, j); err != nil {
		return "", fmt.Errorf("%s: %w", i18n.T("не удалось убрать прежнюю работу в журнал, она осталась на экране"), err)
	}
	return j.ID, nil
}

// JobInfo is one line of the journal.
type JobInfo struct {
	ID      string    `json:"id"`
	Current bool      `json:"current,omitempty"` // the one on the screen
	Started time.Time `json:"started"`
	Updated time.Time `json:"updated"`
	Vehicle string    `json:"vehicle,omitempty"`
	Plate   string    `json:"plate,omitempty"`
	Odo     string    `json:"odo,omitempty"`
	Who     string    `json:"who,omitempty"`
	// Before and After are the verdicts on the snapshots against the
	// tolerances known today; empty without the snapshot.
	Before align.Status `json:"before,omitempty"`
	After  align.Status `json:"after,omitempty"`
}

func (s *Server) jobInfo(j savedJob) JobInfo {
	info := JobInfo{
		ID: j.ID, Started: j.Started, Updated: j.Updated, Vehicle: j.Vehicle,
		Plate: j.Report.Plate, Odo: j.Report.Odo, Who: j.Report.Who,
	}
	var lim *specs.Spec
	if sp, ok := s.db.Get(j.SpecID); ok {
		info.Vehicle = sp.Title()
		if l, ok := s.db.Limits(sp); ok {
			lim = &l
		}
	}
	verdict := func(sn *savedSnapshot) align.Status {
		if fromSaved(sn) == nil {
			return ""
		}
		return specs.Compare(sn.Result, lim).OverallStatus
	}
	info.Before, info.After = verdict(j.Before), verdict(j.After)
	return info
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	out := []JobInfo{}
	s.sess.mu.Lock()
	cur := s.jobLocked()
	s.sess.mu.Unlock()
	if cur.worth() && s.dataPath != "" {
		info := s.jobInfo(cur)
		info.Current = true
		out = append(out, info)
	}

	var ids []string
	if s.dataPath != "" {
		files, _ := os.ReadDir(filepath.Join(s.dataPath, jobsDir))
		for _, f := range files {
			if id, ok := strings.CutSuffix(f.Name(), ".json"); ok && jobIDRe.MatchString(id) && id != cur.ID {
				ids = append(ids, id)
			}
		}
	}
	// The id begins with the date, so the names sort by time.
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	more := max(0, len(ids)-maxJobsListed)
	for _, id := range ids[:len(ids)-more] {
		j, err := readJob(s.jobPath(id))
		if err != nil {
			continue // a damaged file is no reason not to show the others
		}
		j.ID = id
		out = append(out, s.jobInfo(j))
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": out, "more": more})
}

// errNoJob is the answer for a job the journal does not have.
var errNoJob = i18n.Err("такой работы в журнале нет")

// openJob puts a job from the journal on the screen: as it was left, or — with
// Again — only its car and owner, to measure it anew. The job that was on the
// screen goes to the journal first.
func (s *Server) openJob(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID    string `json:"id"`
		Again bool   `json:"again"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()

	var j savedJob
	if req.ID != "" && req.ID == s.sess.id {
		if !req.Again {
			writeJSON(w, http.StatusOK, s.applySessionLocked()) // it is on the screen already
			return
		}
		j = s.jobLocked()
	} else {
		var err error
		path := s.jobPath(req.ID)
		if path == "" {
			err = errNoJob
		} else {
			j, err = readJob(path)
		}
		switch {
		case errors.Is(err, os.ErrNotExist), errors.Is(err, errNoJob):
			writeErr(w, http.StatusNotFound, errNoJob)
			return
		case err != nil:
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("%s: %w", i18n.T("запись журнала не читается"), err))
			return
		}
		j.ID = req.ID
	}
	prev, err := s.archiveLocked()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if req.Again {
		j = savedJob{
			Version: j.Version, SpecID: j.SpecID, FrontSuspension: j.FrontSuspension, RearSuspension: j.RearSuspension,
			RimDiameterIn: j.RimDiameterIn, TrackFrontMM: j.TrackFrontMM, TrackRearMM: j.TrackRearMM, Scope: j.Scope,
			Report: ReportMeta{Plate: j.Report.Plate, Who: j.Report.Who},
		}
	}
	s.clearStand()
	s.restoreLocked(j)
	view := s.applySessionLocked()
	view.Previous = prev
	s.saveJobLocked()
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) deleteJob(w http.ResponseWriter, r *http.Request) {
	path := s.jobPath(r.PathValue("id"))
	if path == "" {
		writeErr(w, http.StatusNotFound, errNoJob)
		return
	}
	switch err := os.Remove(path); {
	case errors.Is(err, os.ErrNotExist):
		writeErr(w, http.StatusNotFound, errNoJob)
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err)
	default:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
