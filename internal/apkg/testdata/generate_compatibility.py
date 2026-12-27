# /// script
# requires-python = ">=3.12"
# dependencies = ["anki==25.09.2"]
# ///
"""Generate synthetic Anki fixtures, then check both exports in fresh collections."""

import io
import json
import math
import struct
import tempfile
import wave
import zlib
from contextlib import closing
from pathlib import Path

from anki.collection import (
    Collection,
    DeckIdLimit,
    ExportAnkiPackageOptions,
    ImportAnkiPackageRequest,
)
from anki.import_export_pb2 import ImportAnkiPackageOptions

OUTPUT = Path(__file__).resolve().parent


def square_png():
    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(
            ">I", zlib.crc32(kind + data)
        )

    header = struct.pack(">IIBBBBB", 16, 16, 8, 2, 0, 0, 0)
    rows = (b"\x00" + b"\x00\x00\xff" * 16) * 16
    return (
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", header)
        + chunk(b"IDAT", zlib.compress(rows))
        + chunk(b"IEND", b"")
    )


def tone_wav():
    data = io.BytesIO()
    with wave.open(data, "wb") as stream:
        stream.setparams((1, 2, 8000, 0, "NONE", "not compressed"))
        samples = [round(4096 * math.sin(math.tau * 440 * i / 8000)) for i in range(800)]
        stream.writeframes(struct.pack("<800h", *samples))
    return data.getvalue()


def add_custom_model(models):
    model = models.new("Vocabulary")
    for field in ("Term", "Meaning", "Hint"):
        models.add_field(model, models.new_field(field))
    template = models.new_template("Translate")
    template["qfmt"] = "{{Term}}{{#Hint}} ({{Hint}}){{/Hint}}"
    template["afmt"] = "{{FrontSide}}<hr id=answer>{{Meaning}}"
    models.add_template(model, template)
    models.add(model)


def render(collection):
    rows = []
    for cid in collection.find_cards(""):
        card = collection.get_card(cid)
        output = card.render_output()
        rows.append(
            {
                "guid": card.note().guid,
                "ord": card.ord,
                "question": output.question_text,
                "answer": output.answer_text,
                "question_audio": [tag.filename for tag in output.question_av_tags],
                "answer_audio": [tag.filename for tag in output.answer_av_tags],
            }
        )
    return sorted(rows, key=lambda row: (row["guid"], row["ord"]))


def export(name, notes, media, count):
    with tempfile.TemporaryDirectory() as tmp:
        with closing(Collection(str(Path(tmp) / "source.anki2"))) as source:
            deck = source.decks.id("Compatibility::" + name)
            if name == "mixed":
                add_custom_model(source.models)
            for filename, data in media.items():
                source.media.write_data(filename, data)
            for guid, model, fields in notes:
                note = source.new_note(source.models.by_name(model))
                note.guid = guid
                note.fields = fields
                source.add_note(note, deck)
            expected = render(source)
            assert len(expected) == count
            for legacy in (False, True):
                package = OUTPUT / (name + ("-legacy" if legacy else "") + ".apkg")
                source.export_anki_package(
                    out_path=str(package),
                    options=ExportAnkiPackageOptions(
                        legacy=legacy, with_media=bool(media),
                        with_scheduling=False, with_deck_configs=False,
                    ),
                    limit=DeckIdLimit(deck),
                )
                with closing(Collection(str(Path(tmp) / (package.stem + ".anki2")))) as dest:
                    dest.import_anki_package(
                        ImportAnkiPackageRequest(
                            package_path=str(package), options=ImportAnkiPackageOptions()
                        )
                    )
                    assert render(dest) == expected, package
                    for filename, data in media.items():
                        assert (Path(dest.media.dir()) / filename).read_bytes() == data
                    print(package.name, len(notes), "notes,", len(expected), "cards")
            return expected


def main():
    optional = "Basic (optional reversed card)"
    mixed = [
        ("notesRev01", "Basic (and reversed card)", ["red", "rouge"]),
        ("notesOpt01", optional, ["blue", "bleu", "y"]),
        ("notesOpt00", optional, ["green", "vert", ""]),
        (
            "notesClz01",
            "Cloze",
            ["{{c1::Paris::capital}} is in {{c2::France}}. Visit {{c1::Paris}}.", "Geography"],
        ),
        ("notesCus01", "Vocabulary", ["cat", "chat", "animal"]),
    ]
    image = [("notesImg01", "Basic", ['<img src="square.png" alt="Blue square">', "Blue"])]
    audio = [("notesAud01", "Basic", ["[sound:tone.wav]", "Tone"])]
    expected = {
        "mixed": export("mixed", mixed, {}, 8),
        "image": export("image", image, {"square.png": square_png()}, 1),
        "audio": export("audio", audio, {"tone.wav": tone_wav()}, 1),
    }
    (OUTPUT / "compatibility.json").write_text(
        json.dumps(expected, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )


if __name__ == "__main__":
    main()
