package media

// EBML/WebM element IDs used to tell audio-only WebM from video containers.
const (
	ebmlSegmentID    = 0x18538067
	ebmlTracksID     = 0x1654AE6B
	ebmlTrackEntryID = 0xAE
	ebmlTrackTypeID  = 0x83
	ebmlClusterID    = 0x1F43B675
)

// webmMIME inspects the EBML Tracks element of a WebM stream to tell
// audio-only from video containers. mimetype.Detect only reads the DocType and
// reports video/webm for every WebM; ok is false when no track information is
// found (callers keep the detected MIME).
func webmMIME(data []byte) (string, bool) {
	if len(data) < 4 || data[0] != 0x1A || data[1] != 0x45 || data[2] != 0xDF || data[3] != 0xA3 {
		return "", false
	}
	var audio, video bool
	scanWebM(data, &audio, &video)
	switch {
	case video:
		return "video/webm", true
	case audio:
		return "audio/webm", true
	default:
		return "", false
	}
}

// ebmlVint reads an EBML variable-length integer. With keepMarker the marker
// bit is kept (element IDs); otherwise it is stripped (element sizes).
func ebmlVint(data []byte, pos int, keepMarker bool) (uint64, int, bool) {
	if pos < 0 || pos >= len(data) {
		return 0, 0, false
	}
	first := data[pos]
	mask := byte(0x80)
	width := 1
	for width <= 8 && first&mask == 0 {
		mask >>= 1
		width++
	}
	if width > 8 || pos+width > len(data) {
		return 0, 0, false
	}
	v := uint64(first)
	if !keepMarker {
		v = uint64(first & (mask - 1))
	}
	for i := 1; i < width; i++ {
		v = v<<8 | uint64(data[pos+i])
	}
	return v, width, true
}

// ebmlElement reads the element header at pos and returns its ID and payload
// bounds. An unknown size (all size value bits set) extends to the end of data.
func ebmlElement(data []byte, pos int) (id uint64, start, end int, ok bool) {
	id, idLen, ok := ebmlVint(data, pos, true)
	if !ok {
		return 0, 0, 0, false
	}
	size, sizeLen, ok := ebmlVint(data, pos+idLen, false)
	if !ok {
		return 0, 0, 0, false
	}
	start = pos + idLen + sizeLen
	maxSize := uint64(1)<<(7*sizeLen) - 1
	if size == maxSize {
		return id, start, len(data), true
	}
	if size > uint64(len(data)-start) {
		return 0, 0, 0, false
	}
	return id, start, start + int(size), true
}

// scanWebM walks EBML children until Segment and then its children until
// Tracks. WebM tracks precede the first Cluster, so the scan is bounded by the
// Tracks element and never reads media payloads.
func scanWebM(data []byte, audio, video *bool) {
	pos := 0
	for pos < len(data) {
		id, start, end, ok := ebmlElement(data, pos)
		if !ok {
			return
		}
		if id == ebmlSegmentID {
			scanSegment(data[start:end], audio, video)
			return
		}
		pos = end
	}
}

func scanSegment(data []byte, audio, video *bool) {
	pos := 0
	for pos < len(data) {
		id, start, end, ok := ebmlElement(data, pos)
		if !ok {
			return
		}
		switch id {
		case ebmlTracksID:
			scanTracks(data[start:end], audio, video)
			return
		case ebmlClusterID:
			return
		}
		pos = end
	}
}

func scanTracks(data []byte, audio, video *bool) {
	pos := 0
	for pos < len(data) {
		id, start, end, ok := ebmlElement(data, pos)
		if !ok {
			return
		}
		if id == ebmlTrackEntryID {
			scanTrackEntry(data[start:end], audio, video)
		}
		pos = end
	}
}

func scanTrackEntry(data []byte, audio, video *bool) {
	pos := 0
	for pos < len(data) {
		id, start, end, ok := ebmlElement(data, pos)
		if !ok {
			return
		}
		if id == ebmlTrackTypeID && start < end && end-start <= 8 {
			var trackType uint64
			for _, b := range data[start:end] {
				trackType = trackType<<8 | uint64(b)
			}
			switch trackType {
			case 1:
				*video = true
			case 2:
				*audio = true
			}
		}
		pos = end
	}
}
