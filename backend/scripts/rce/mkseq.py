"""Build a Vidispine SequenceDocument the way the old Cantemo editor does:
1 video track plus 8 audio tracks (one per source channel), timebase 1/50.

usage: python3 mkseq.py OUT_FILE VXID:SRC_IN:SRC_OUT [VXID:SRC_IN:SRC_OUT ...]
  SRC_IN / SRC_OUT are frames at 50 fps in the source item. Clips are placed
  one after another in the given order.

example: python3 mkseq.py seq.xml VX-516952:500:1000 VX-516952:3000:3500
"""

import sys

TIMEBASE = 50
AUDIO_TRACKS = 8


def timepoint(tag, samples):
    return (
        f"<{tag}><samples>{samples}</samples><timeBase><numerator>1</numerator>"
        f"<denominator>{TIMEBASE}</denominator></timeBase></{tag}>"
    )


def track(clips, audio, source_track):
    pos = 0
    segments = ""
    for vxid, src_in, src_out in clips:
        src_in, src_out = int(src_in), int(src_out)
        length = src_out - src_in
        segments += (
            f"<segment><item>{vxid}</item><sourceTrack>{source_track}</sourceTrack>"
            f"{timepoint('in', pos)}{timepoint('out', pos + length)}"
            f"{timepoint('sourceIn', src_in)}{timepoint('sourceOut', src_out)}</segment>"
        )
        pos += length
    return "<track>" + ("<audio>true</audio>" if audio else "") + segments + "</track>"


def main():
    if len(sys.argv) < 3:
        sys.exit(__doc__)
    out = sys.argv[1]
    clips = [c.split(":") for c in sys.argv[2:]]
    doc = (
        '<SequenceDocument xmlns="http://xml.vidispine.com/schema/vidispine">'
        + track(clips, False, 1)
        + "".join(track(clips, True, i) for i in range(1, AUDIO_TRACKS + 1))
        + "</SequenceDocument>"
    )
    with open(out, "w") as f:
        f.write(doc)


if __name__ == "__main__":
    main()
