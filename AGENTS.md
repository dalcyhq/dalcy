# Instructions for agents

To edit video with dalcy, run `dalcy guide` and follow its output. It comes from the installed program, so it matches
that version.

Tests live in the private `dalcyhq/dalcy-test` repository. See `docs/testing.md` before running or changing them.

Tests and manual checks must make no audible sound, helper scripts included: start Chrome with `--mute-audio` and run
players with a null audio output (`SDL_AUDIODRIVER=dummy` for ffplay).
