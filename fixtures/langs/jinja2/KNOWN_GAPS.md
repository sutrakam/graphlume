# Jinja2 known gaps

None for macros and blocks. The grammar loses the tags around a `{{ }}` in an HTML
attribute and starts a tag's node at the end of the tag before it, so both are
read from the text of the template instead.

## Not definitions (decided, not gaps)

`{% extends %}`, `{% include %}`, `{% import %}`, `{% set %}`, `{% for %}`,
`{% call %}`, `endmacro` and `endblock` tags, `{{ NAME() }}` calls, the text of
a `{# comment #}` and what stands between `{% raw %}` and `{% endraw %}`.
