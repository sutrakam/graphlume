       IDENTIFICATION DIVISION.
       PROGRAM-ID. ORDERS.
       DATA DIVISION.
       WORKING-STORAGE SECTION.
           EXEC SQL INCLUDE SQLCA END-EXEC.
       01  WS-TOTAL        PIC 9(5) VALUE ZERO.
           EXEC SQL
               DECLARE C1 CURSOR FOR SELECT ID FROM ORDERS
           END-EXEC.
       77  WS-I            PIC 99.
       PROCEDURE DIVISION.
       MAIN-PARA.
           PERFORM LOAD-PARA THRU LOAD-EXIT.
           EXEC SQL SELECT 1 INTO :WS-I FROM T END-EXEC.
           IF WS-I = 1
               EXEC CICS RETURN END-EXEC
           END-IF.
           DISPLAY "EXEC SQL".
      *    EXEC SQL COMMENTED OUT
           STOP RUN.
       LOAD-PARA.
           EXEC SQL
               UPDATE ORDERS
                  SET DONE = 1
           END-EXEC
           PERFORM CHECK-PARA.
       LOAD-EXIT.
           EXIT.
       CHECK-PARA.
           DISPLAY "DONE".
