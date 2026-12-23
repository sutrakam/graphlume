namespace Shop.Stock
{
    // The only method called Add in the project.
    public class Inventory // def cs.Inventory
    {
        public void Add(string sku) { } // def cs.Inventory.Add
    }

    // A project type that shares its name with a library type.
    public static class Path // def cs.Path
    {
        public static string Combine(string a, string b) { return a + b; } // def cs.Path.Combine
    }

    public static class Console // def cs.Console
    {
        public static void WriteLine(string s) { } // def cs.Console.WriteLine
    }
}
