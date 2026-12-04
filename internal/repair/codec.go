package repair

// Das Nötigste aus H.264- und HEVC-Parametersätzen, um Slice-Köpfe zu prüfen und die Bildnummer
// (Picture Order Count) zu lesen – daraus folgt bei B-Frames die Darstellungsreihenfolge.

type h264SPS struct {
	separateColour  bool
	log2MaxFrameNum int
	pocType         int
	log2MaxPocLsb   int
	frameMbsOnly    bool
}

func parseH264SPS(nal []byte) *h264SPS {
	if len(nal) < 4 {
		return nil
	}
	r := &bitReader{b: rbsp(nal[1:])}
	s := &h264SPS{}
	profile := r.u(8)
	r.skip(16) // Einschränkungen, Level
	r.ue()     // sps_id
	switch profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		chroma := r.ue()
		if chroma == 3 {
			s.separateColour = r.flag()
		}
		r.ue() // bit_depth_luma
		r.ue() // bit_depth_chroma
		r.skip(1)
		if r.flag() { // Skalierungsmatrizen
			lists := 8
			if chroma == 3 {
				lists = 12
			}
			for i := 0; i < lists; i++ {
				if r.flag() {
					size := 16
					if i >= 6 {
						size = 64
					}
					last, next := int64(8), int64(8)
					for j := 0; j < size; j++ {
						if next != 0 {
							next = (last + r.se() + 256) % 256
						}
						if next != 0 {
							last = next
						}
					}
				}
			}
		}
	}
	s.log2MaxFrameNum = int(r.ue()) + 4
	s.pocType = int(r.ue())
	switch s.pocType {
	case 0:
		s.log2MaxPocLsb = int(r.ue()) + 4
	case 1:
		r.skip(1)
		r.se()
		r.se()
		for i, n := 0, int(r.ue()); i < n && i < 256; i++ {
			r.se()
		}
	}
	r.ue() // max_num_ref_frames
	r.skip(1)
	r.ue() // Breite
	r.ue() // Höhe
	s.frameMbsOnly = r.flag()
	if r.err != nil || s.log2MaxFrameNum > 16 || s.log2MaxPocLsb > 16 {
		return nil
	}
	return s
}

type hevcParams struct {
	spsOK           bool
	separateColour  bool
	log2MaxPocLsb   int
	ppsOK           bool
	dependentSlices bool
	outputFlag      bool
	extraBits       int
}

func (h *hevcParams) parseSPS(nal []byte) {
	if len(nal) < 3 {
		return
	}
	r := &bitReader{b: rbsp(nal[2:])}
	r.skip(4)
	maxSub := int(r.u(3))
	r.skip(1)
	r.skip(96) // profile_tier_level: allgemeiner Teil
	prof, lvl := make([]bool, maxSub), make([]bool, maxSub)
	for i := 0; i < maxSub; i++ {
		prof[i], lvl[i] = r.flag(), r.flag()
	}
	if maxSub > 0 {
		for i := maxSub; i < 8; i++ {
			r.skip(2)
		}
	}
	for i := 0; i < maxSub; i++ {
		if prof[i] {
			r.skip(88)
		}
		if lvl[i] {
			r.skip(8)
		}
	}
	r.ue() // sps_id
	if r.ue() == 3 {
		h.separateColour = r.flag()
	}
	r.ue() // Breite
	r.ue() // Höhe
	if r.flag() {
		r.ue()
		r.ue()
		r.ue()
		r.ue()
	}
	r.ue()
	r.ue()
	h.log2MaxPocLsb = int(r.ue()) + 4
	h.spsOK = r.err == nil && h.log2MaxPocLsb <= 16
}

func (h *hevcParams) parsePPS(nal []byte) {
	if len(nal) < 3 {
		return
	}
	r := &bitReader{b: rbsp(nal[2:])}
	r.ue()
	r.ue()
	h.dependentSlices = r.flag()
	h.outputFlag = r.flag()
	h.extraBits = int(r.u(3))
	h.ppsOK = r.err == nil
}

type sliceInfo struct {
	pocLsb int64
	idr    bool
}

// sliceHeader prüft den Kopf des ersten Slice eines Bildes und liest die Bildnummer (soweit möglich).
func (w *walker) sliceHeader(x nalInfo) (sliceInfo, bool) {
	ls := 1
	if w.ref.hevc {
		ls = 2
	}
	if len(x.payload) <= ls {
		return sliceInfo{}, false
	}
	r := &bitReader{b: rbsp(x.payload[ls:])}
	var si sliceInfo
	if w.ref.hevc {
		h := w.ref.h265
		r.skip(1) // first_slice_segment_in_pic_flag (=1)
		if x.typ >= 16 && x.typ <= 23 {
			r.skip(1)
		}
		if r.ue() > 63 { // pps_id
			return si, false
		}
		if h == nil || !h.spsOK || !h.ppsOK {
			return si, r.err == nil
		}
		r.skip(h.extraBits)
		if r.ue() > 2 { // slice_type
			return si, false
		}
		if h.outputFlag {
			r.skip(1)
		}
		if h.separateColour {
			r.skip(2)
		}
		si.idr = x.typ == 19 || x.typ == 20
		if !si.idr {
			si.pocLsb = int64(r.u(h.log2MaxPocLsb))
		}
		return si, r.err == nil
	}
	s := w.ref.h264
	r.ue() // first_mb_in_slice (=0)
	if r.ue() > 9 {
		return si, false
	}
	if r.ue() > 255 {
		return si, false
	}
	if s == nil {
		return si, r.err == nil
	}
	if s.separateColour {
		r.skip(2)
	}
	r.skip(s.log2MaxFrameNum)
	if !s.frameMbsOnly && r.flag() {
		r.skip(1)
	}
	si.idr = x.typ == 5
	if si.idr && r.ue() > 65535 {
		return si, false
	}
	if s.pocType == 0 {
		si.pocLsb = int64(r.u(s.log2MaxPocLsb))
	}
	return si, r.err == nil
}

type pocState struct {
	prevMsb, prevLsb int64
	started          bool
}

// pocOf berechnet die Bildnummer nach H.264 (POC-Typ 0) bzw. HEVC. ok=false: Reihenfolge nicht
// bestimmbar (anderer POC-Typ, Parametersatz fehlt) – dann bleibt es bei der Decodierreihenfolge.
func (w *walker) pocOf(x nalInfo) (poc int64, reset bool, ok bool) {
	si, hok := w.sliceHeader(x)
	if !hok {
		return 0, false, false
	}
	var maxLsb int64
	var isRef bool
	if w.ref.hevc {
		h := w.ref.h265
		if h == nil || !h.spsOK || !h.ppsOK {
			return 0, false, false
		}
		maxLsb = 1 << uint(h.log2MaxPocLsb)
		// BLA/IDR setzen die Zählung zurück, CRA nur am Anfang des Stroms
		reset = (x.typ >= 16 && x.typ <= 20) || (x.typ == 21 && !w.poc.started)
		isRef = x.tid == 0 && !(x.typ >= 6 && x.typ <= 9) && !(x.typ <= 14 && x.typ%2 == 0)
	} else {
		s := w.ref.h264
		if s == nil || s.pocType == 1 {
			return 0, false, false
		}
		if s.pocType == 2 { // Darstellungs- = Decodierreihenfolge
			return 0, false, false
		}
		maxLsb = 1 << uint(s.log2MaxPocLsb)
		reset = si.idr
		isRef = x.refIdc != 0
	}
	if reset {
		w.poc.prevMsb, w.poc.prevLsb = 0, 0
	}
	lsb := si.pocLsb
	msb := w.poc.prevMsb
	switch {
	case lsb < w.poc.prevLsb && w.poc.prevLsb-lsb >= maxLsb/2:
		msb += maxLsb
	case lsb > w.poc.prevLsb && lsb-w.poc.prevLsb > maxLsb/2:
		msb -= maxLsb
	}
	if reset && w.ref.hevc {
		msb = 0
	}
	if isRef || reset {
		w.poc.prevMsb, w.poc.prevLsb = msb, lsb
	}
	w.poc.started = true
	return msb + lsb, reset, true
}
