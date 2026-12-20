-- 0052_proof_predates_edit: a compiler edge whose proof was carried across a
-- package that stopped parsing is high, not exact, and says why.
--
-- Before this, the go/types pass kept the last good proof of calls into and
-- within a Go package that no longer parsed at exact, with the detail
-- "<detail>; compiler proof carried from the last build that could parse
-- package <p>". No compiler had read the code those edges join, and a first
-- index of the same tree had them at high or medium (audit item I2). An edge
-- whose proof predates the code is now stored at high, source compiler, with
-- the detail "<detail>; compiler proof predates the edit to ..." and how to
-- prove it again (registry.StaleDetail); the next compiler pass that proves it
-- raises it back to exact.
--
-- This rewrites the rows an index written before it holds in the old form, so
-- that the readers (which find them by the new note) see and count them. No
-- other row changes; nothing is rebuilt.
UPDATE edges
   SET confidence = CASE WHEN confidence = 'exact' THEN 'high' ELSE confidence END,
       detail = substr(detail, 1, instr(detail, '; compiler proof carried from the last build that could parse package ') - 1)
             || '; compiler proof predates the edit to package '
             || substr(detail, instr(detail, '; compiler proof carried from the last build that could parse package ')
                               + length('; compiler proof carried from the last build that could parse package '))
             || ', which does not parse; run graphlume resolve to re-prove once it does'
 WHERE source_id = 1
   AND instr(COALESCE(detail, ''), '; compiler proof carried from the last build that could parse package ') > 0;
