@interface Audited {
    int level() default 1;
    String owner();
}

interface Limits {
    int MAX = 10;
    String UNIT = "kg", ZONE = "eu";
}
