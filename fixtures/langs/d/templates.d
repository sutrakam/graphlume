module templates;

template Box(T)
{
    T value;
    T get() { return value; }
}

mixin template Counted()
{
    int count;
    void bump() { count++; }
}
