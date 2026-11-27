"""Build a Vidispine SequenceDocument the way the old Cantemo editor does:
1 video track plus one audio track per source channel.

usage: python3 mkseq.py OUT_FILE CLIP [CLIP ...]
  CLIP = VXID:SRC_IN:SRC_OUT[:FPS[:CHANNELS]]
    SRC_IN / SRC_OUT  frames in the source item, at FPS (default 50)
    CHANNELS          audio channels in the source (default 8)

  Clips are placed one after another in the given order. Every timepoint
  (in/out and sourceIn/sourceOut) is written in ONE timebase, 1/50 by default
  (SEQ_TIMEBASE=25 to change): Cantemo reads all source positions in the cut's
  timebase and ignores a segment's own one. Source frames are converted from
  FPS. The number of audio tracks is the largest CHANNELS; a clip with fewer
  channels is left out of the higher audio tracks.

examples:
  python3 mkseq.py seq.xml VX-516952:500:1000 VX-516952:3000:3500
  python3 mkseq.py seq.xml VX-516952:0:500:50:8 VX-519332:7500:9000:25:16
"""

import os
import sys

# Timebase for positions in the cut; override with SEQ_TIMEBASE=25 etc.
SEQ_TIMEBASE = int(os.environ.get("SEQ_TIMEBASE", "50"))


def timepoint(tag, samples, timebase):
    return (
        f"<{tag}><samples>{samples}</samples><timeBase><numerator>1</numerator>"
        f"<denominator>{timebase}</denominator></timeBase></{tag}>"
    )


def parse(spec):
    parts = spec.split(":")
    vxid, src_in, src_out = parts[0], int(parts[1]), int(parts[2])
    fps = int(parts[3]) if len(parts) > 3 else 50
    channels = int(parts[4]) if len(parts) > 4 else 8
    if (src_in * SEQ_TIMEBASE) % fps or (src_out * SEQ_TIMEBASE) % fps:
        sys.exit(f"{spec}: in/out are not whole 1/{SEQ_TIMEBASE} samples")
    # Convert source frames to samples in the cut's timebase.
    return vxid, src_in * SEQ_TIMEBASE // fps, src_out * SEQ_TIMEBASE // fps, channels


def track(clips, audio, source_track):
    pos = 0
    segments = ""
    for vxid, src_in, src_out, channels in clips:
        length = src_out - src_in
        if not audio or source_track <= channels:
            segments += (
                f"<segment><item>{vxid}</item><sourceTrack>{source_track}</sourceTrack>"
                f"{timepoint('in', pos, SEQ_TIMEBASE)}"
                f"{timepoint('out', pos + length, SEQ_TIMEBASE)}"
                f"{timepoint('sourceIn', src_in, SEQ_TIMEBASE)}"
                f"{timepoint('sourceOut', src_out, SEQ_TIMEBASE)}</segment>"
            )
        pos += length
    return "<track>" + ("<audio>true</audio>" if audio else "") + segments + "</track>"


def main():
    if len(sys.argv) < 3:
        sys.exit(__doc__)
    out = sys.argv[1]
    clips = [parse(c) for c in sys.argv[2:]]
    audio_tracks = max(c[3] for c in clips)
    doc = (
        '<SequenceDocument xmlns="http://xml.vidispine.com/schema/vidispine">'
        + track(clips, False, 1)
        + "".join(track(clips, True, i) for i in range(1, audio_tracks + 1))
        + "</SequenceDocument>"
    )
    with open(out, "w") as f:
        f.write(doc)


if __name__ == "__main__":
    main()
