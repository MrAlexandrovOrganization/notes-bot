"""Build the secret-free iPhone shortcut on macOS with Apple's signing tool."""
import pathlib
import plistlib
import subprocess
import tempfile
import uuid

ROOT = pathlib.Path(__file__).resolve().parents[1]
OUT = ROOT / "frontends/web/webapp/Notes.shortcut"
URL = "https://notes.mralexandrov.duckdns.org/finance/events"
# ICU regular expression. Replace the whole message before the network action.
# Accept only tagged input. Reject the complete envelope, including its title,
# if a known secret marker or a standalone numeric verification code appears.
SENSITIVE = (
    r"(?is)\A(?:(?!(?:push|push\+|sms)\r?\n)|.*(?:"
    r"код|парол|подтвержд|подтверд|никому|не сообщ|не передава|секрет|одноразов|"
    r"вход(?:а|е|у|ом)?\b|авторизац|верификац|code|otp|passw|login|sign.?in|"
    r"\b(?:pin|пин)\b|https?://|token|cv[cv]|\b(?:\d[ -]?){13,19}\b|"
    r"\n[ \t]*[\d -]{3,}\s*\z|[\u200b-\u200f\ufeff]"
    r")).*\z"
)


def text(value="", ref=None):
    item = {"string": value}
    if ref:
        item["attachmentsByRange"] = {"{%d, 1}" % len(value): ref}
        item["string"] += "\ufffc"
    return {"WFSerializationType": "WFTextTokenString", "Value": item}


def fields(**items):
    return {"WFSerializationType": "WFDictionaryFieldValue", "Value": {
        "WFDictionaryFieldValueItems": [
            {"WFKey": text(k), "WFItemType": 0, "WFValue": v}
            for k, v in items.items()]}}


def build():
    actions = []
    questions = []

    def action(name, label, **params):
        uid = str(uuid.uuid5(uuid.NAMESPACE_URL, URL + label)).upper()
        params.update(UUID=uid, CustomOutputName=label)
        actions.append({"WFWorkflowActionIdentifier": "is.workflow.actions." + name,
                        "WFWorkflowActionParameters": params})
        return {"Type": "ActionOutput", "OutputUUID": uid, "OutputName": label}

    def setting(label, prompt, default):
        questions.append(dict(ActionIndex=len(actions), Category="Parameter",
                              ParameterKey="WFTextActionText", Text=prompt, DefaultValue=default))
        return action("gettext", label, WFTextActionText=default)

    token = setting("Ключ Notes", "Вставьте ключ из Notes → Журнал уведомлений. Не вводите пароль.", "")
    body = action("text.replace", "Проверенный текст",
                  WFInput=text(ref={"Type": "ExtensionInput"}),
                  WFReplaceTextFind=SENSITIVE, WFReplaceTextReplace="",
                  WFReplaceTextRegularExpression=True, WFReplaceTextCaseSensitive=False)
    group = str(uuid.uuid5(uuid.NAMESPACE_URL, URL + "guard")).upper()
    action("conditional", "Есть данные", GroupingIdentifier=group, WFControlFlowMode=0,
           WFCondition=100, WFInput={"Type": "Variable", "Variable": {
               "WFSerializationType": "WFTextTokenAttachment", "Value": body}})
    now = action("date", "Получено", WFDateActionMode="Current Date")
    timestamp = action("format.date", "Время", WFDate={"WFSerializationType": "WFTextTokenAttachment",
                       "Value": now}, WFDateFormatStyle="Custom", WFDateFormat="yyyy-MM-dd'T'HH:mm:ssXXX")
    action("downloadurl", "Ответ Notes", WFURL=URL, WFHTTPMethod="POST",
           WFHTTPBodyType="JSON", WFHTTPHeaders=fields(Authorization=text("Bearer ", token)),
           WFJSONValues=fields(envelope=text(ref=body), received_at=text(ref=timestamp)))
    action("conditional", "Конец", GroupingIdentifier=group, WFControlFlowMode=2)
    return dict(WFWorkflowClientVersion="4000", WFWorkflowActions=actions, WFWorkflowImportQuestions=questions,
                WFWorkflowHasShortcutInputVariables=True, WFWorkflowTypes=[],
                WFWorkflowInputContentItemClasses=["WFStringContentItem"],
                WFWorkflowIcon=dict(WFWorkflowIconStartColor=463140863, WFWorkflowIconGlyphNumber=59511),
                WFWorkflowMinimumClientVersion=900, WFWorkflowMinimumClientVersionString="900")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        unsigned = pathlib.Path(tmp) / "Notes.shortcut"
        unsigned.write_bytes(plistlib.dumps(build(), fmt=plistlib.FMT_XML))
        subprocess.run(["shortcuts", "sign", "--mode", "anyone", "--input", unsigned,
                        "--output", pathlib.Path(tmp) / "signed.shortcut"], check=True)
        OUT.write_bytes((pathlib.Path(tmp) / "signed.shortcut").read_bytes())
