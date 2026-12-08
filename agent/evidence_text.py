"""Reader-visible words used by the evidence wording guard."""
import functools
import re
import string


@functools.lru_cache(maxsize=2048)
def evidence_plain_text(text):
    """Resolve CommonMark escapes and presentation without splitting identifiers."""
    prefix = "EVIDENCEPLAINTEXTTOKEN"
    while prefix in text:
        prefix += "X"
    # Protect code and escaped punctuation before considering emphasis delimiters.
    fence = (r"^ {0,3}(?P<fence>(?P<char>[`~])(?P=char){2,})[^\n]*\n(?P<block>.*?)"
             r"(?:^ {0,3}(?P=fence)(?P=char)*[ \t]*(?:\n|\Z)|\Z)")
    code = r"(?<!`)(?P<ticks>`+)(?!`)(?P<code>.*?)(?<!`)(?P=ticks)(?!`)"
    escape = rf"(?P<escape>\\[{re.escape(string.punctuation)}])|(?P<break>\\\r?\n)"
    protected, pieces, end = [], [], 0
    for match in re.finditer(f"{fence}|{code}|{escape}", text, flags=re.M | re.S):
        pieces.append(text[end:match.start()])
        if match["block"] is not None:
            value = match["block"]
        elif match["code"] is not None:
            value = re.sub(r"\r\n?|\n", " ", match["code"])
            if value.startswith(" ") and value.endswith(" ") and value.strip(" "):
                value = value[1:-1]
        else:
            value = match["escape"][1:] if match["escape"] is not None else "\n"
        protected.append(value)
        pieces.append(f"{prefix}{len(protected) - 1}{prefix}")
        end = match.end()
    pieces.append(text[end:])
    text = "".join(pieces)
    # A delimiter must flank text, not close on punctuation before another word.
    stars = (r"(?:(?<![^\W_])|(?=\*+[^\W_]))(?<!\*)(\*+)(?!\*)([^\s*](?:[^*]*?[^\s*])?)"
             r"(?:(?<=[^\W_])\1(?!\*)|\1(?![^\W_]|\*))")
    underscores = r"(?<!\w)(_+)(?!_)([^\s_](?:(?:[^_]|(?<=\w)_(?=\w))*?[^\s_])?)\1(?!\w)"
    while True:
        plain = re.sub(underscores, r"\2", re.sub(stars, r"\2", text))
        if plain == text:
            break
        text = plain
    text = re.sub(prefix + r"(\d+)" + prefix, lambda m: protected[int(m[1])], text)
    return " ".join(text.split())
