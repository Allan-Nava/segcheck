<p align="center">
  <img src="docs/assets/logo.svg" alt="segcheck" width="96" height="96">
</p>

<h1 align="center">segcheck</h1>

<p align="center"><strong>Check what your HLS/DASH segments <em>actually contain</em> — not just what the manifest claims.</strong></p>

<p align="center"><a href="https://allan-nava.github.io/segcheck/">allan-nava.github.io/segcheck</a></p>

<p align="center">
  <a href="https://github.com/Allan-Nava/segcheck/releases"><img alt="Latest release" src="https://img.shields.io/github/v/tag/Allan-Nava/segcheck?label=release&sort=semver&color=10b981"></a>
  <a href="https://github.com/Allan-Nava/segcheck/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/Allan-Nava/segcheck/actions/workflows/ci.yml/badge.svg"></a>
  <a href="LICENSE"><img alt="License: PolyForm Noncommercial 1.0.0" src="https://img.shields.io/badge/license-PolyForm%20Noncommercial%201.0.0-f59e0b"></a>
  <img alt="Go" src="https://img.shields.io/github/go-mod/go-version/Allan-Nava/segcheck?color=10b981">
  <img alt="Zero dependencies" src="https://img.shields.io/badge/dependencies-0-10b981">
</p>

---

**segcheck downloads media segments, parses their bytes, and compares the media against the manifest.** Point it at a master playlist or an MPD and it reports the defects a manifest cannot express: segments that do not join up, a 1080p rung that codes 720p, declared durations that drift from the real ones, renditions that are not on a shared timeline.

```
$ segcheck check https://cdn.example/master.m3u8

🔴 BAD    continuity  1080p seg 412    gap of +512ms: previous segment ends at 824.512s, this one starts at
                                       825.024s, with no EXT-X-DISCONTINUITY
                     ↳ the player has nothing to show for this interval: expect a stall or a skip
🔴 BAD    resolution  1080p            manifest declares 1920x1080, the bitstream codes 1280x720
                     ↳ the rendition is not the resolution the ladder promises
🟡 WARN   bitrate     720p seg 38      segment peaks at 3.10 Mbps but BANDWIDTH declares 2.40 Mbps (+29%)
                     ↳ BANDWIDTH must be an upper bound: under-declaring makes players choose a rendition
                       their connection cannot sustain
🟢 OK     alignment   ladder           renditions aligned at 6 shared segment indexes (tolerance 100ms)

22 checks: 18 OK, 1 WARN, 3 BAD, 0 ERROR — 18 segments, 24.5 MiB in 4.1s
```

## Why this exists

Every HLS/DASH checker reads the manifest. The manifest is a set of *claims*, and the interesting failures are the ones where the claims and the media disagree:

| The manifest says | segcheck reads the segments and answers |
|---|---|
| `#EXTINF:6.000` | Is the media really 6.000s, or 5.184s and drifting? |
| `RESOLUTION=1920x1080` | What does the H.264 SPS / the `avc1` sample entry actually code? |
| Segment 41 follows segment 40 | Does 41's first timestamp equal 40's last one, or is there a 512ms hole? |
| `BANDWIDTH=2400000` | What is the measured peak segment bitrate? |
| Four renditions | Do their segment boundaries land on the same timeline, so ABR switching is seamless? |
| `<S t="360000" d="180000"/>` | Does the fragment's `tfdt` agree with the `@t` the MPD promised? |

None of those questions can be answered without downloading the bytes.

**No ffmpeg, no ffprobe, no cgo, no dependencies.** The MPEG-TS, ISO-BMFF/CMAF, H.264 SPS and ADTS parsers are all in-tree, standard library only. `segcheck` is one static binary that runs from your laptop, a cron job, or CI.

## Install

```bash
# Homebrew (macOS only — Homebrew on Linux does not support casks)
brew install --cask allan-nava/tap/segcheck

# Go — every platform, including Linux Homebrew users
go install github.com/Allan-Nava/segcheck/cmd/segcheck@latest

# Docker (linux/amd64 and linux/arm64)
docker run --rm ghcr.io/allan-nava/segcheck:latest check https://cdn.example/master.m3u8

# Or grab a binary from the releases page
```

**macOS, if you download an archive rather than using Homebrew:** the binaries are
not yet Developer ID signed or notarised, so Gatekeeper kills them on first run —
and from a terminal it does that silently, with exit 137 and no message, which
looks like a broken build rather than a signing gap. Clear the quarantine flag:

```bash
xattr -d com.apple.quarantine ./segcheck
```

The cask does this for you (SC-65). Real notarisation is SC-94.

The image is the static binary and a CA bundle: no shell, no package manager,
non-root, and the same build as the release archive for that version.
[docs/running-in-containers.md](docs/running-in-containers.md) has Compose and
Kubernetes `CronJob` recipes.

### In GitHub Actions

```yaml
- uses: Allan-Nava/segcheck@v0.5.1
  with:
    manifest: https://cdn.example/master.m3u8
    args: --renditions 3 --segments 4 --profile apple
    exit-on: bad          # fail the job on a BAD finding; omit to only report
```

A composite action, so it costs a download rather than an image pull, and runs on
Linux and macOS runners. It installs the release archive, **verifies it against the
published `checksums.txt`**, writes the report to the job summary and leaves it in a
file the next step can read:

| | |
|---|---|
| `manifest` | the URL to check (required) |
| `args` | any segcheck flags, verbatim |
| `exit-on` | `warn`, `bad` or `error` — the gate. Empty by default, because a check that ran is a success |
| `output` | `markdown` by default, which the job summary renders |
| `summary` | write the report to the job summary (default `true`) |
| `version` | a tag like `v0.5.1`, or `latest`. Pin it for a reproducible job |
| → `report` | path to the report file |
| → `exit-code` | segcheck's exit code |

There is one passthrough input rather than one input per flag on purpose: a second
copy of the CLI's surface in `action.yml` would go stale the first time a flag
changed, and a passthrough cannot. `--exit-on` is segcheck's own gate, not
something the action invents.

## Usage

```bash
# The whole ladder, six segments per rendition
segcheck check https://cdn.example/master.m3u8

# A live stream: sample the live edge, which is what a joining viewer gets
segcheck check https://cdn.example/live.m3u8 --from edge --segments 12

# DASH is the same command
segcheck check https://cdn.example/manifest.mpd

# Protected content: is it actually encrypted, and is the clear lead the one
# you asked your packager for?
segcheck check https://cdn.example/manifest.mpd --clear-lead 2s

# A low-latency ladder: fetch two segments' worth of EXT-X-PART parts and
# check they reconstruct the segments a normal player would fetch
segcheck check https://cdn.example/ll.m3u8 --parts 2

# Run Apple's HLS Authoring Specification over the measurements — opt-in,
# because a conformance rule you cannot turn off is a wall of findings
segcheck check https://cdn.example/master.m3u8 --profile apple

# Ask two CDN edges for the same segments and compare the bytes
segcheck check https://cdn.example/live.m3u8 --pop 203.0.113.7 --pop 198.51.100.4

# Watch the live edge for two minutes: a packager that stopped publishing
# serves a flawless playlist, and only a second look tells the two apart
segcheck check https://cdn.example/live.m3u8 --watch 2m

# Keep it cheap on a big ladder: top and bottom rungs plus a spread between
segcheck check https://cdn.example/master.m3u8 --renditions 3 --segments 4

# A report to paste into an incident doc
segcheck check https://cdn.example/master.m3u8 --output markdown > report.md

# Metrics for the run that happens on a timer instead of in front of a person
segcheck check https://cdn.example/master.m3u8 --output prometheus \
  > /var/lib/node_exporter/textfile_collector/segcheck.prom
segcheck check https://cdn.example/master.m3u8 --output otlp \
  | curl -sS -H 'Content-Type: application/json' --data-binary @- \
      "$OTLP_ENDPOINT/v1/metrics"

# The run that has to be read rather than queried. The webhook is never a flag
export SEGCHECK_SLACK_WEBHOOK=...
segcheck check https://cdn.example/live.m3u8 --output slack

# Did it get *worse*? Save a run, compare a later one against it
segcheck check https://cdn.example/master.m3u8 --output json > baseline.json
segcheck check https://cdn.example/master.m3u8 --baseline baseline.json --exit-on bad

# Gate CI on the result
segcheck check https://cdn.example/master.m3u8 --exit-on bad

# An AES-128 stream: without the key every content check is blind
segcheck check https://cdn.example/master.m3u8 --key-env SEGCHECK_KEY
segcheck check https://cdn.example/master.m3u8 --key-file /run/secrets/content.key

# Or let segcheck fetch it from the URI EXT-X-KEY names — off by default,
# because pointing a checker at a key server is a request to a system that
# logs, rate-limits and sometimes bills
segcheck check https://cdn.example/master.m3u8 --fetch-keys
```

**The content key is never a flag value.** `--key-env` names an environment
variable and `--key-file` a path; a key in `argv` lands in shell history, in the
process list and in every CI log that echoes its own invocation, and unlike a
password it cannot be rotated without re-encrypting the content. The same rule
governs credentials, which go in `--header` values the caller reads from the
environment.

`--output slack` is for the run that has to be *read* rather than queried: a Block Kit message, worst finding first, with each problem's hint under it. Set `SEGCHECK_SLACK_WEBHOOK` and segcheck posts it; leave it unset and the payload goes to stdout to be inspected or piped somewhere else. The webhook is only ever read from the environment — it is a credential, and a flag lands in shell history and in the log of every CI run that used it, which is the same rule `--key-env` exists for. A delivery that fails exits non-zero and quotes what Slack said, because a report that never arrived is segcheck failing to do what it was told rather than a finding about the stream; the URL never appears in that message. Three of Slack's limits are enforced rather than discovered — a 150-character `plain_text` header, 3000 characters per text field, 50 blocks — since exceeding any of them is a bare 400 that names no block, and the message is bounded to fifteen findings with the count of what it left out, because a report silently showing the first fifteen of two hundred problems reads as fifteen problems. Slack's mrkdwn reserves `&`, `<` and `>`, and a `container` finding on an origin that served an HTML error page with a 200 quotes `<html>`, so everything is escaped: unescaped, the finding arrives mangled in exactly the situation that produced it.

`--output prometheus` and `--output otlp` are for the cron job rather than the operator, and what they leave out is the design. A finding's target names the exact thing that was looked at — `720p seg 38` — which is what makes the text report useful and what makes it poison as a metric label: a live stream has different segments every run, so a `target` label would mint a new series every tick and never retire one, and a minutely job would bury the operator's Prometheus in dead series within a week. Neither format carries a target. What they carry is the aggregate, whose shape is fixed by the check set instead of by the stream: a count per check per status, the worst severity per check, the worst overall, and the facts of the run itself. That answers the two questions a dashboard is for — did this stream go bad, and which check said so — and the detail behind an alert is one `--output json` away. Every check present in a run states all four statuses including the zeros, so an alert reads `segcheck_findings{status="BAD"} > 0` rather than having to reason about a series that does not exist yet; a check that falls silent disappears entirely, so catching *that* needs `absent()`, and the `# HELP` text says so. The severity scale is this project's own order, so 3 is `ERROR` — a check that could not run — ranking above 2, a defect it did find.

`--summary-file FILE` is for a supervisor rather than a person: on top of whatever `--output` produced, it writes the verdict — worst status, counts per status, segments sampled, the problems worst first — as compact JSON in at most 4096 bytes, which is what Kubernetes keeps of a container's termination message. In a Pod, `--summary-file /dev/termination-log` therefore puts the verdict in the Pod's status, where a controller reads it without any access to logs and without the Pod writing to the API; [streamprobe-operator](https://github.com/Allan-Nava/streamprobe-operator) runs segcheck that way, one CronJob per stream. A message is capped at 200 bytes so a single long one cannot push the rest out, and the problems that do not fit are counted in `omitted`, because a list silently cut at ten reads as ten problems. A file that cannot be written exits 1.

`--baseline run.json` answers the question a single run cannot: not "is this bad" but "did this get worse". Give it a file `--output json` wrote earlier and the diff arrives as ordinary findings on a `baseline` check, so it sorts worst-first with everything else, renders in every format, and `--exit-on bad` gates on a regression without knowing it came from a comparison. What it compares is decided by what is actually stable between two runs, and most of a finding is not. A rendition is stable and one of its segments is not — a live stream has different segments every run, so `720p seg 38` is never `720p seg 41` — which is the same reason the metric renderers carry no target label. So a check is compared *per rendition*, folding in whatever it said about that rendition's segments: without that, a stream breaking would go unreported, because the rendition-level OK is replaced by a segment-level BAD and the pair looks deleted rather than worse. A measurement has to move more than 10% to count, since a measured number wobbles between runs; it is compared only against the same unit, because a check that changed bps to Mbps has not found a different stream. A message is compared only for a finding that carries no measurement at all — `resolution` says "coded 1280x720 matches the declared resolution" and nothing else, so there the message *is* the observation, and that is how a resolution that moved gets caught in the case where both runs agree with their own manifest and neither is a defect. A check that reported in the baseline and reports nothing now is an `ERROR`, not a `BAD`: the stream is not known to be broken, the coverage is known to have a hole. One caveat worth knowing: comparing two runs taken with different sampling flags reports the sampling change, not a stream change — drop `--renditions` from one and the rungs it stopped sampling are correctly reported as gone.

**Exit status is 0 whenever the check ran**, findings or not — a check that ran *is* a success. Use `--exit-on warn|bad|error` when you want a non-zero exit for CI.

## What it checks

| Check | What it compares | Worst status |
|---|---|---|
| `manifest` | The manifest parses, and what shape it is | BAD |
| `fetch` | Every sampled segment is reachable, and none was truncated by the byte cap | ERROR |
| `init` | The `EXT-X-MAP` / DASH initialisation segment is available | ERROR |
| `container` | The bytes are the media they claim to be — an origin error page served with a 200 lands here | BAD |
| `continuity` | Each segment starts where the previous one ended; MPEG-TS continuity-counter breaks (packet loss) | BAD |
| `duration` | Declared `EXTINF` / `@d` against the real media duration, per segment and accumulated; `TARGETDURATION` compliance | BAD |
| `discontinuity` | `EXT-X-DISCONTINUITY` against the timeline reset it promises — a tag with nothing behind it is a decoder flush the viewer pays for and nobody asked for — and `EXT-X-DISCONTINUITY-SEQUENCE` across the ladder, so two rungs never put the same media on two different timelines | BAD |
| `timeline` | A DASH `SegmentTimeline` `@t` against the fragment's `tfdt` | BAD |
| `bitrate` | Measured peak and average against the declared `BANDWIDTH`, in both directions | WARN |
| `resolution` | The coded resolution in the bitstream against the declared `RESOLUTION` | BAD |
| `keyframe` | Every segment carries a random access point — an IDR, an HEVC IRAP, an fMP4 sync sample — so it can be switched into at all | BAD |
| `framerate` | The measured frame rate against the declared `FRAME-RATE` / `@frameRate`, and rungs whose rate is unrelated to the rest of the ladder | WARN |
| `audio` | The sampling rate, channel layout and codec the media actually carries against `CHANNELS` / `@audioSamplingRate` / `AudioChannelConfiguration` / `CODECS`, and any of them changing part-way through a rendition | BAD |
| `captions` | CEA-608/708 caption data actually in the video bitstream — an SEI message or a CMAF `c608`/`c708` track — against `CLOSED-CAPTIONS` / DASH `Accessibility` | BAD |
| `adbreak` | SCTE-35 splice points in the media — a TS signalling PID or an `emsg` — against `EXT-X-DATERANGE`/`EXT-X-CUE-OUT`/DASH `EventStream`, and whether either lands on a segment boundary at all | BAD |
| `subtitles` | WebVTT and TTML segments actually parse, and their cue times overlap the segment the manifest put them in — the `X-TIMESTAMP-MAP` drift no manifest checker can see | BAD |
| `tracks` | Expected video/audio present, codecs match `CODECS`, track layout stable across segments | BAD |
| `alignment` | Segment boundaries across renditions, so ABR switching does not glitch | BAD |
| `encryption` | Declared protection against what the segments carry, whether a supplied key actually decrypts them, and — for SAMPLE-AES and CENC, which protect the samples and not the container — which half of the tool could run at all | BAD |
| `pop` | With `--pop`, the same segment URLs fetched through several CDN edges and compared byte for byte — a stale edge plays perfectly and plays the wrong content | BAD |
| `cache` | Whether the CDN is actually caching: `X-Cache`, `CF-Cache-Status`, `Age` and their vendor spellings per segment, a live edge served entirely from the origin, and segments the origin tells caches not to store | BAD |
| `byterange` | Whether the origin honours an HTTP `Range` request, measured once per host rather than once per segment: fatal to a stream addressed in byte ranges, free to one that is not, and a warning either way when `Accept-Ranges: bytes` claims support the origin does not have | BAD |
| `ladder` | Duplicate rungs, inverted rungs, dangling `AUDIO` groups, missing `CODECS` | BAD |
| `codecstring` | The whole `CODECS` string, not just its first component: video profile, level and tier against `avcC`/`hvcC`/`av1C`/`vpcC` or the parameter set, and the audio object type against the `esds` configuration — reported in both directions, because declaring below the media hides a rung and declaring above it hides viewers | BAD |
| `videorange` | `VIDEO-RANGE=SDR\|HLG\|PQ` and DASH's CICP transfer descriptor against the transfer characteristic the media really codes — the difference between an HDR delivery and one the audience sees two different ways | BAD |
| `clear` | Whether protected media is actually encrypted, sample by sample (`saiz`), and how long its clear lead really is — the defect nobody notices until a rights-holder audit | BAD |
| `scheme` | The common encryption scheme the media really uses — `schm`, cross-checked against the `tenc` crypt pattern — against the one the manifest declares, and a ladder that mixes schemes | BAD |
| `drm` | The DRM systems the initialisation segment's `pssh` boxes advertise against the ones the manifest promises (`ContentProtection`, `KEYFORMAT`) — the difference between a stream that plays on Chrome and one that also plays on Xbox | BAD |
| `iframe` | `EXT-X-I-FRAME-STREAM-INF` trick-play ranges fetched and read: each must resolve to a keyframe and to nothing else, and the rung must sit on the same timeline as the video it belongs to | BAD |
| `profile` | With `--profile apple`, the measurable subset of Apple's HLS Authoring Specification: peak-to-average bit rate, consistent segment durations, an IDR at every segment start, average bit rate against the tier the resolution implies, and a frame rate constant within a rung and shared across the ladder. Every finding names its rule and puts the measured value beside the limit | WARN |
| `dvr` | The oldest segment the DVR window still promises — DASH `timeShiftBufferDepth`, or an HLS playlist's own span — is fetched and parsed, and when it is not there, four more probes bisect the window for how much of it the origin really holds. It is the only promise nobody collects on purpose | BAD |
| `availability` | A dynamic MPD's live edge is computed, not listed: the `UTCTiming` source it names is honoured, the skew against this machine's clock is reported, and the computed edge is probed against what the origin actually has in both directions | BAD |
| `pdt` | `EXT-X-PROGRAM-DATE-TIME` against the media: that it never goes backwards, that it advances at the media's rate, and that every rung of the ladder maps the same media to the same wall clock | BAD |
| `parts` | Low-latency `EXT-X-PART` parts fetched and compared with the segment they make up: contiguity, coverage, `INDEPENDENT=YES` against the real sync sample, and measured length against `PART-TARGET` | BAD |
| `watch` | With `--watch`, what the live edge actually does: new-segment latency, a stall, a packager that stopped publishing, an edge advancing every poll and still losing ground against real time, and one that moves backwards | BAD |
| `period` | A multi-period MPD read as one presentation: whether each Period's media lands where `@presentationTimeOffset` maps it, and whether the resolution or codec changes across a boundary. Every other check is scoped to a period too, so consecutive Periods are never compared as competing rungs of one ladder. A Period whose position nothing in the MPD determines is reported as a hole in the coverage, never placed at a guess | BAD |

A multi-period MPD is one presentation, not several. Each `Period` restarts its own media timeline, so nothing in a segment says which period it came from and a defect at a boundary is invisible from either side: every period checks out perfectly on its own and the join is the thing nobody looked at. Segment placement is arbitrated by the media — `@presentationTimeOffset` says which media time a period begins at, the template says how far into the period each segment starts, and the `tfdt` settles it — and the boundary is checked for the encoder change a new period is so often there to carry. A period's first segment is allowed to begin before the period does, because a segment grid does not divide by a boundary and the player trims the head; audio is left out of the placement reading entirely for the same reason, since an AAC grid straddles almost every boundary there is. Where a Period begins is itself derived rather than read: `@start` is optional, and a Period without one begins where the previous one ended, which is only knowable if that one stated a `@duration`. A Period held in another document behind an `xlink:href` states neither here, so the Period after it has no derivable position at all — segcheck says so and places nothing, because the alternative is printing the presentation's beginning for media five minutes into it.

`EXT-X-DISCONTINUITY` is an instruction, not a description: it tells the player to throw its decoder away and start again. `continuity` reads it as a licence — a jump here is expected rather than a defect — and the other direction is the half nobody looks at, because neither the manifest nor the media is individually wrong. A tag over a timeline that runs straight through it, on media that did not change shape either, is a flush and a re-initialisation performed for no reason; a packager emitting one per segment costs a hitch per segment. RFC 8216 is what keeps this honest: the tag signals a change of encoding as well as of timestamps, so a continuous timeline over media that really did change codec, track layout or size is the tag doing its job.

Whether an origin honours a `Range` request is a property of the host, not of a segment, and it is the one delivery fault that can break a stream outright while every byte of media on disk is perfect. A playlist packaged as byte ranges of one resource — HLS `EXT-X-BYTERANGE`, or DASH `SegmentBase` with an `indexRange`, which is the whole on-demand profile — does not degrade against an origin with range support off; it fails, and it fails wearing a media defect's clothes, because every segment a player asks for arrives as the entire file. The timeline then overlaps itself, the durations come out hundreds of percent long and the transport-stream continuity counters break at every join, so the one misconfiguration is reported as eight problems with the content. `byterange` names the cause once, for the host, above all of it. The other half is the familiar shape: `Accept-Ranges: bytes` is a claim and answering a Range request is the fact, so an origin that advertises support it does not have is warned about whatever this stream needs, because the next thing to read that header will believe it. What it is deliberately not is a defect everywhere it appears — a stream that addresses whole resources never sends a `Range` at all, so an origin ignoring one costs it nothing but a more expensive seek, and that is reported at OK. The probe is free on a stream already using byte ranges, since the sample itself asked the question, and costs one small request per host otherwise.

A live edge has to advance at 1× real time, which is not the same claim as "it advanced". A packager publishing two seconds of media every three moves every single time it is looked at and still loses a second of ground per three, so the live latency grows without bound until the viewer's buffer is gone and they rebuffer at a moment nothing in the stream explains. `--watch` measures the media published against the wall clock over the whole window, because no pair of polls can show it. The edge going backwards is the other shape a stall check reads as health — the newest segment changed, which is what a working edge does — and it is a packager that restarted or a POP answering with an older playlist.

A dynamic MPD is checked against its own clock, not this machine's. `availabilityStartTime` makes the live edge a computed claim rather than a listed one, so segcheck resolves the `UTCTiming` source the MPD names — `http-head`, `http-iso`, `http-xsdate` and `direct` — re-expands the segment list against that answer, and reports the skew. Without it a laptop thirty seconds fast asks for segments the packager has not published and reports the resulting 404s as a broken origin. NTP sources are named and skipped rather than silently ignored.

A trick-play rung is checked as media rather than skipped. `EXT-X-I-FRAME-STREAM-INF` declares byte ranges the packager computed, and nothing in the manifest says whether they landed on keyframes; when they did not, the scrub preview shows a grey frame and it gets reported as a player bug. The rung is deliberately kept out of every other check — one picture where two seconds of media are expected is a hole in the timeline, a duration mismatch and a bitrate ten times the declared, which is the same trap subtitle renditions sprang.

Low-latency HLS is read as well as delivered: `EXT-X-PART-INF`, `EXT-X-SERVER-CONTROL`, `EXT-X-PART` and `EXT-X-PRELOAD-HINT`. The parts of a segment are fetched and compared with the segment itself, because a packager muxes the two separately and they can disagree — and when they do, a viewer on the low-latency path gets different media from one fetching whole segments. The preload hint is parsed and never fetched: it is designed to block until the media exists, and a checker that blocked on one would hang instead of reporting. Whether the origin keeps its side of the low-latency protocol — holding a blocking reload until the part exists, answering `_HLS_skip` with a delta update that merges, keeping rendition reports current — is a question about requests rather than bytes, and [latencyprobe](https://github.com/Allan-Nava/latencyprobe) answers it: it acts as the player and times the answers.

Containers understood: **MPEG-TS** (PAT/PMT, PES timestamps, continuity counters, H.264 and HEVC/H.265 parameter sets for the real resolution), **fragmented MP4 / CMAF** (`moov` for timescale, codec and coded size; `mvex`/`trex` defaults; `tfdt`/`trun` for the timeline; `sidx` for single-file DASH, addressed by byte range), **packed audio** (ADTS AAC and MPEG-1/2 audio, with the ID3 `transportStreamTimestamp` that gives audio-only renditions a timeline), and **WebVTT and TTML/IMSC** subtitle segments. Audio format is read where each container actually states it: the `AudioSampleEntry` in fMP4, the `dac3`/`dec3` box for AC-3 and E-AC-3 (whose `channelcount` field is not to be trusted), and the ADTS header everywhere else.

## When *not* to use it

- **You want continuous monitoring with history and alerting.** Use Prometheus and friends; segcheck is a check you run, not a service. Pair it with [checkfleet](https://github.com/Allan-Nava/checkfleet) if you want its findings alongside the rest of your fleet.
- **You need per-frame QoE or visual quality metrics** (VMAF, PSNR, artefact detection). segcheck reads structure and timing, never decoded pixels.
- **Your segments are full-segment AES-128 encrypted and you cannot supply the key.** Those bytes are opaque by design; segcheck says so and skips the content checks rather than pretending.
- **You want to know whether your origin delivers low-latency HLS correctly** — blocking playlist reloads, delta updates, rendition reports, how soon a new part reaches a player. segcheck reads what is published; [latencyprobe](https://github.com/Allan-Nava/latencyprobe) acts as the player and checks how the server answers.
- **You want to validate against every clause of RFC 8216.** segcheck checks what it can verify against the media, not the whole spec.

## Sampling, and what it costs

segcheck downloads real media, so it is worth knowing what it will pull. Per run: `renditions × segments` segments, plus one initialisation segment per rendition. Defaults (6 segments, all renditions) against a five-rung 1080p ladder is roughly 100–200 MB. Trim it with `--renditions` and `--segments`; a capped `--renditions` always keeps the top and bottom rungs, because that is where ladder defects concentrate.

`--parts N` adds the parts of the N newest sampled segments per rendition — a segment's worth of bytes each, split across many small requests. `--parts 0` switches the low-latency checks off; a stream that publishes no `EXT-X-PART` never pays for them either way.

`--pop ADDR` fetches every sampled segment again through that edge, so N edges cost N+1 copies of the sample. It connects to the address while still sending the original `Host` and TLS server name, which is what makes it the same request to a different edge rather than a different request.

`--watch` adds manifests, not media: one request per selected rendition every re-read interval — `TARGETDURATION` in HLS, `minimumUpdatePeriod` in DASH — for as long as you asked for. The segments are downloaded once, at the start.

Requests carry a `segcheck/<version>` User-Agent so you can tell a check apart from real traffic in your access logs.

## Development

```bash
go test ./...              # unit + end-to-end tests against a synthetic origin
go test -race ./...
go build ./cmd/segcheck
```

There are no binary fixtures in this repository. `internal/media/mediatest` *builds* MPEG-TS, fMP4 and ADTS segments with known timestamps and resolutions, so every parser is tested against media whose correct answer is known by construction — and the end-to-end tests plant one defect at a time in an `httptest` origin and assert segcheck finds exactly that, and that a clean stream produces nothing above OK.

## Roadmap

[ROADMAP.md](ROADMAP.md) is the milestone view — what is in flight, what is
next, what is deliberately later. It is generated from [BACKLOG.md](BACKLOG.md),
which is the single source of truth for planned work: every item has a stable
`SC-n` id that commits and CHANGELOG entries reference.

Shipped in **v0.2.0**: HEVC coded resolution, keyframe alignment, frame rate,
`sidx`/`SegmentBase`, AV1/VP9, parser fuzzing. In flight for **v0.3.0**:
everything in a stream that is not the video track — audio layout and rate,
CEA-608/708 captions, WebVTT and TTML subtitles, SCTE-35 ad signalling, and
AES-128 so the content checks run on a protected stream at all. For **v0.4.0**:
the live edge and CDN behaviour, and wallclock correctness —
`EXT-X-PROGRAM-DATE-TIME` and the DVR window checked against the media rather
than taken at their word. For **v0.5.0**: metrics and chat outputs, and the
measurable subset of the Apple HLS Authoring Spec and DASH-IF IOP behind an
opt-in `--profile`. For **v0.6.0**: content protection in depth — which DRM
system the segments really carry, and media that is in the clear while the
manifest says it is protected, neither of which needs a key. (`cenc` versus
`cbcs` is already read, since the bitstream checks had to know which half of
the media they could see.)

## License

[PolyForm Noncommercial 1.0.0](LICENSE) — free for noncommercial use. For commercial use, open an issue.
