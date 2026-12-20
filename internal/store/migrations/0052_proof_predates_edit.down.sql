-- Undo 0052: the rows go back to what a build before it reads. A carried
-- proof takes its old note and exact again; an edge lowered after an edit
-- loses its note and is exact again, which is what that build kept, and its
-- next compiler pass settles it.
UPDATE edges
   SET confidence = 'exact',
       detail = substr(detail, 1, instr(detail, '; compiler proof predates the edit to package ') - 1)
             || '; compiler proof carried from the last build that could parse package '
             || substr(detail,
                       instr(detail, '; compiler proof predates the edit to package ') + length('; compiler proof predates the edit to package '),
                       instr(detail, ', which does not parse; run graphlume resolve to re-prove once it does')
                         - instr(detail, '; compiler proof predates the edit to package ') - length('; compiler proof predates the edit to package '))
 WHERE source_id = 1
   AND instr(COALESCE(detail, ''), '; compiler proof predates the edit to package ') > 0
   AND instr(detail, ', which does not parse; run graphlume resolve to re-prove once it does') > 0;
UPDATE edges
   SET confidence = 'exact',
       detail = substr(detail, 1, instr(detail, '; compiler proof predates the edit to ') - 1)
 WHERE source_id = 1
   AND instr(COALESCE(detail, ''), '; compiler proof predates the edit to ') > 0;
