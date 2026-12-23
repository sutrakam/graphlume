namespace Shop.Pricing
{
    public struct Money
    {
        public static Money operator +(Money a, Money b) => a;
        public static implicit operator decimal(Money m) => 0m;
        ~Money() { }
    }
}
