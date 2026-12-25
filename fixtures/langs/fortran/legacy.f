C     CALL FAKE(X)
C
      PROGRAM MAIN
      REAL X, Y
      X = 1.0
* another comment, CALL FAKE2(X)
      CALL COMPUT(X,
     &            Y,
     1            2.0)
      PRINT *, 'a string that goes on
     & to the next line'
      END

c     subroutine commented(x)
      SUBROUTINE COMPUT(A,
     $                  B, C)
      REAL A, B, C
D     CALL TRACE(A)
      DO 10 I = 1, 10
        B = B + SCALED(A, C) ! CALL FAKE3(X)
     +      + 1.0
10    CONTINUE
      RETURN
      END

      REAL FUNCTION SCALED(A, C)
      REAL A, C
      SCALED = A * C                                                    00000270
      END
