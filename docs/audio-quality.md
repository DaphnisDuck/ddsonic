# Audio Quality

Set the output sample rate, speaker buffer size, resample quality, and FFmpeg transport in `config.toml` in ddsonic's config directory, `~/.config/ddsonic` unless [another applies](configuration.md#config-directory).

## Configuration

Add these settings to your config file as needed:

```toml
# Output sample rate in Hz: 0 detects it, or 22050, 44100, 48000, 96000, 192000
sample_rate = 0

# Speaker buffer in milliseconds (50-5000)
buffer_ms = 250

# Resample quality (1-4, where 4 is best)
resample_quality = 4

# How FFmpeg hands decoded audio to the player: 32 (float) or 16 (integer)
bit_depth = 32
```

All settings are optional. The defaults are shown above.

## What they do

| Setting            | Effect                                                                 |
|--------------------|------------------------------------------------------------------------|
| `sample_rate`      | The rate the player's output runs at. `0` uses the default output device's rate where it can be read (macOS), else 44100. The operating system or the device may convert it again. |
| `buffer_ms`        | Lower values reduce latency. Higher values reduce glitches. Try 200 if audio pops, or 2000 for unstable radio streams. |
| `resample_quality` | How closely the player converts natively decoded audio (MP3, FLAC, WAV, Ogg Vorbis, Spotify) whose rate differs from `sample_rate`: Lagrange polynomial interpolation through 2 × `resample_quality` neighbouring samples. 4 gives the best quality; 1 is fastest. FFmpeg converts the audio it decodes to `sample_rate` itself, so this does not apply to it. |
| `bit_depth`        | How FFmpeg hands decoded audio to the player. `32`, the default when `bit_depth` is not set, is 32-bit float PCM: it keeps detail below 16-bit resolution and levels above full scale for the player's own volume and EQ. `16` is 16-bit integer PCM, which rounds to 16-bit resolution and clips at full scale, at half the data rate. FFmpeg decodes m4a, aac, alac, opus, wma, webm and aiff files, files the native decoders cannot open, and the streams that need it. Natively decoded formats (MP3, FLAC, WAV, Ogg Vorbis) are not affected. This is a transport precision, not the source's bit depth or the device's. |

After its volume and EQ, the player hands its output to its audio library, Oto, as 32-bit float samples limited to full scale, whichever `bit_depth` is set. The operating system and the device settle the format the device plays, and may convert the samples again. No setting makes playback bit-perfect: volume, EQ and sample rate conversion change the samples.

## Quick recipes

**A device that runs at 96 kHz**:

```toml
sample_rate = 96000
resample_quality = 4
```

A higher rate saves the operating system a conversion when the device runs at that rate. It adds no detail to a source recorded at a lower rate.

**Low-latency / low-capacity hardware**:

```toml
sample_rate = 44100
buffer_ms = 200
resample_quality = 1
```

**Unstable radio connection**:

```toml
buffer_ms = 2000
```

This can add up to two seconds of playback latency. It gives the audio device more time to handle short network interruptions.

Live HTTP radio also uses an automatic decoded-audio jitter buffer. If the
network has no data, cliamp outputs silence without blocking the UI. It waits
for a short refill before it resumes. This avoids rapid sound breaks. A source
that stays slower than its audio bitrate can still have silent gaps. cliamp
cannot reconstruct missing audio.

Changes take effect when you next start cliamp.
