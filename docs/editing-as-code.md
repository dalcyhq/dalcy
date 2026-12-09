# Editing as Code

An agent edits video by writing a file, and the file is what makes that work. A project file is text that an agent
can write and change in checked steps, that dalcy can check before and after a render, and that stays behind as the
record of the edit.

Editing as Code (EaC) brings the idea of Infrastructure as Code to video editing. Instead of cutting by hand on a
timeline, you write the edit in a YAML file: the footage, the part of each shot to use, grades, titles,
transitions and the output format. dalcy checks the file, renders it, and checks the render against it. The file
records the edit. Running it again needs the file, the footage, any other file the project names (such as a lookup
table, a captions file or an image) and the fonts its titles use. It does not need the person or the agent that
wrote it.

- **Declarative.** The edit is a YAML file, `edit.dalcy.yaml`, that names the media, the clips, their effects and
  transitions, and the output. There is no timeline to drag.
- **Reproducible.** `dalcy render` reads the project file, the footage and the other files the project names, and
  needs no agent and no AI model. Two renders of the same file with the same dalcy, ffmpeg and fonts gave
  byte-identical output.
- **Reusable.** Clips refer to footage by a name listed under `media:`. Point that name at another file and the same
  edit runs on the new footage, a one-line change. Clip in and out times are times in the source, so the new
  footage must be long enough. `dalcy check` reports a clip that runs past its footage's end.
- **Versionable.** The edit is plain text, so git can diff, review and merge it. `dalcy check --json` reports the
  file's revision, a SHA-256 of its bytes. `dalcy edit plan --base` refuses a plan written against another revision.
- **Verifiable.** `dalcy check` loads the file before any render and reports problems with their line and column
  where it can. A project file it cannot open is reported without them. An unknown field is an error. `dalcy verify`
  compares a rendered file with the project (length, frame count, format, black picture, silence, cuts) and exits 3
  when a check fails.
- **Agent-native.** Every command except `guide` takes `--json`. `dalcy guide` prints the instructions an agent
  follows. `dalcy edit plan` and `dalcy edit apply` let an agent change a project with a checked list of operations.
