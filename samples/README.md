# Samples

Drop `.wav` files (16/24-bit PCM or 32-bit float, any sample rate; they are
resampled on load) in this folder and they appear in each channel's **wav**
source selector on the next page reload. No restart needed. Bounces from
the `recordings` folder are listed there too, so a take can be played back on
a channel.

The WAV source only loads files from these two folders (and SoundFont/MIDI
sources only from `soundbanks` and `midifiles`). The console has no login,
so it never opens arbitrary paths on request. The folder is `samplesDir` in
`config.json`.
