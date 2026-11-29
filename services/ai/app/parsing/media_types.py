# This mapping is deliberately conservative. It mirrors the public Go upload
# contract, so an accepted source always has a deterministic Docling filename
# and never depends on a best-effort parser fallback. The values are canonical
# media types, not HTTP Content-Type headers; parameters are not accepted.
_DOCLING_FILENAMES = {
    "application/pdf": "document.pdf",
    "text/html": "document.html",
    "text/markdown": "document.md",
    "text/x-markdown": "document.md",
    "text/plain": "document.txt",
    "application/ini": "document.txt",
    "text/ini": "document.txt",
    "text/x-ini": "document.txt",
    "text/yaml": "document.txt",
    "application/yaml": "document.txt",
    "application/x-yaml": "document.txt",
    "text/x-c": "document.txt",
    "text/x-c++": "document.txt",
    "text/x-cpp": "document.txt",
    "application/x-c": "document.txt",
}

SUPPORTED_DOCUMENT_MEDIA_TYPES = frozenset(_DOCLING_FILENAMES)


def normalized_media_type(value: str) -> str:
    return value.strip().lower()


def is_supported_document_media_type(value: str) -> bool:
    return normalized_media_type(value) in SUPPORTED_DOCUMENT_MEDIA_TYPES


def docling_filename_for_media_type(file_media_type: str) -> str:
    media_type = normalized_media_type(file_media_type)
    try:
        return _DOCLING_FILENAMES[media_type]
    except KeyError as exc:
        raise ValueError(f"unsupported document media type: {media_type or 'empty'}") from exc
