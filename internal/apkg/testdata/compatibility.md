# Synthetic Anki compatibility fixtures

Each pair comes from one temporary collection created by Python Anki 25.09.2.
The generator calls `Collection.export_anki_package` for one deck with
scheduling and deck configurations disabled. The plain filename uses
`legacy=False` (`collection.anki21b`), the `-legacy.apkg` filename uses
`legacy=True` (`collection.anki21`). Both contain a compatibility stub
`collection.anki2`. Only the image and audio pairs include media.

| Deck suffix | GUID | Card ordinals | Question → answer content |
| --- | --- | --- | --- |
| mixed | notesRev01 | 0, 1 | red → rouge and rouge → red |
| mixed | notesOpt01 | 0, 1 | blue → bleu and bleu → blue (`Add Reverse` = `y`) |
| mixed | notesOpt00 | 0 | green → vert (empty `Add Reverse`) |
| mixed | notesClz01 | 0 | [capital] is in France. Visit [...]. → Paris is in France. Visit Paris. |
| mixed | notesClz01 | 1 | Paris is in [...]. Visit Paris. → Paris is in France. Visit Paris. |
| mixed | notesCus01 | 0 | cat (animal) → chat |
| image | notesImg01 | 0 | `<img src="square.png" alt="Blue square">` → Blue |
| audio | notesAud01 | 0 | `[sound:tone.wav]` → Tone |

`Compatibility::mixed` has five notes and eight cards. Both Cloze answers add
`Geography` from Back Extra. The custom Vocabulary template uses three fields,
`{{Term}}{{#Hint}} ({{Hint}}){{/Hint}}` and `{{FrontSide}}<hr id=answer>{{Meaning}}`.
`Compatibility::image` and `Compatibility::audio` each have one Basic note
and one card. The attachments are a 16 × 16 RGB PNG and a 100 ms 440 Hz
mono PCM WAV at 8 kHz, 16 bits.

[Exact Anki output](compatibility.json) records `Card.render_output()` per
GUID and zero-based ordinal, including FrontSide repetition, Cloze HTML
and extracted audio filenames. Anki replaces the sound directive with a play
marker and keeps the audio on the question side. The output excludes CSS,
browser execution, visual layout and playback. Cloze question attributes
contain hidden answers, so this reference HTML is for tests only.

To regenerate from the repository root, run
`uv run --python 3.12 internal/apkg/testdata/generate_compatibility.py`.
This replaces the six packages and JSON. Each export is imported into a fresh
collection and checked against the source rendering and media bytes.
Compare GUIDs, ordinals and rendered content across runs. Anki assigns fresh
internal IDs and timestamps, so package bytes may change.
