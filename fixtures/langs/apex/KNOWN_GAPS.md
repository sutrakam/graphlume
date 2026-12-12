# Apex known gaps

## Fields and constants

`public static final Integer MAX_LINES = 50;` and `private Integer count;` are
not extracted: no Apex query names a field yet. Java, whose grammar Apex
resembles, lists fields; Apex should too.
