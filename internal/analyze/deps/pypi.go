package deps

import (
	"regexp"
	"strings"
)

var pypiSeparators = regexp.MustCompile(`[-_.]+`)

// NormalizePyPI is PEP 503 name normalisation: case-insensitive, with runs of
// "-", "_" and "." equivalent.
func NormalizePyPI(name string) string {
	return pypiSeparators.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
}

// pypiModules maps well-known distributions to the top-level modules they
// install, for the common cases where the two differ or where knowing them for
// certain lets "not imported" be said. Keys are PEP 503 normalised.
//
// The table only ever ADDS evidence. A distribution missing from it falls back
// to name heuristics, and no match then says nothing.
var pypiModules = map[string][]string{
	"aiohttp": {"aiohttp"}, "ansible": {"ansible"}, "attrs": {"attr", "attrs"},
	"beautifulsoup4": {"bs4"}, "bleach": {"bleach"}, "celery": {"celery"},
	"certifi": {"certifi"}, "cryptography": {"cryptography"}, "django": {"django"},
	"djangorestframework": {"rest_framework"}, "fastapi": {"fastapi"}, "flask": {"flask"},
	"gunicorn": {"gunicorn"}, "httpx": {"httpx"}, "idna": {"idna"}, "jinja2": {"jinja2"},
	"lxml": {"lxml"}, "markdown": {"markdown"}, "markupsafe": {"markupsafe"},
	"numpy": {"numpy"}, "opencv-python": {"cv2"}, "pandas": {"pandas"}, "paramiko": {"paramiko"},
	"pillow": {"PIL"}, "protobuf": {"google.protobuf"}, "psycopg2": {"psycopg2"},
	"psycopg2-binary": {"psycopg2"}, "pycryptodome": {"Crypto"}, "pydantic": {"pydantic"},
	"pygments": {"pygments"}, "pyjwt": {"jwt"}, "pymysql": {"pymysql"}, "pyopenssl": {"OpenSSL"},
	"python-dateutil": {"dateutil"}, "python-dotenv": {"dotenv"}, "python-jose": {"jose"},
	"python-multipart": {"multipart"}, "pyyaml": {"yaml"}, "redis": {"redis"},
	"requests": {"requests"}, "scikit-learn": {"sklearn"}, "scipy": {"scipy"},
	"setuptools": {"setuptools", "pkg_resources"}, "sqlalchemy": {"sqlalchemy"},
	"starlette": {"starlette"}, "tornado": {"tornado"}, "twisted": {"twisted"},
	"urllib3": {"urllib3"}, "uvicorn": {"uvicorn"}, "werkzeug": {"werkzeug"},
	// More distributions whose import name is not their own.
	"biopython": {"Bio"}, "discord-py": {"discord"}, "django-cors-headers": {"corsheaders"},
	"django-debug-toolbar": {"debug_toolbar"}, "django-environ": {"environ"}, "django-filter": {"django_filters"},
	"dnspython": {"dns"}, "gitpython": {"git"}, "google-api-python-client": {"googleapiclient", "apiclient"},
	"grpcio": {"grpc"}, "grpcio-tools": {"grpc_tools"}, "kafka-python": {"kafka"},
	"mysql-connector-python": {"mysql"}, "mysqlclient": {"MySQLdb"}, "opencv-contrib-python": {"cv2"},
	"opencv-python-headless": {"cv2"}, "pdfminer-six": {"pdfminer"}, "pycryptodomex": {"Cryptodome"},
	"pymongo": {"pymongo", "bson", "gridfs"}, "pymupdf": {"fitz", "pymupdf"}, "pynacl": {"nacl"},
	"pyserial": {"serial"}, "python-decouple": {"decouple"}, "python-docx": {"docx"},
	"python-json-logger": {"pythonjsonlogger"}, "python-ldap": {"ldap"}, "python-magic": {"magic"},
	"python-pptx": {"pptx"}, "python-slugify": {"slugify"}, "python-telegram-bot": {"telegram"},
	"pyzmq": {"zmq"}, "scikit-image": {"skimage"}, "websocket-client": {"websocket"},
}

// PyPIModuleCount is how many distributions the table holds.
func PyPIModuleCount() int { return len(pypiModules) }

// PyPIModulesKnown reports whether the modules a distribution installs are
// known rather than guessed from its name.
func PyPIModulesKnown(dist string) bool {
	_, known := pypiModules[NormalizePyPI(dist)]
	return known
}

// PyPIModules lists the top-level modules a distribution installs, or, when it is
// not in the table, the ones its name suggests.
func PyPIModules(dist string) []string {
	norm := NormalizePyPI(dist)
	if known, ok := pypiModules[norm]; ok {
		return known
	}
	under := strings.ReplaceAll(norm, "-", "_")
	out := []string{under, strings.ReplaceAll(norm, "-", ".")}
	for _, affix := range []string{"python_", "py_"} {
		if strings.HasPrefix(under, affix) {
			out = append(out, strings.TrimPrefix(under, affix))
		}
	}
	if strings.HasSuffix(under, "_python") {
		out = append(out, strings.TrimSuffix(under, "_python"))
	}
	return out
}
