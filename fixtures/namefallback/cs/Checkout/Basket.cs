using System;
using System.Collections.Generic;
using System.IO;

namespace Shop.Checkout
{
    // This namespace never imports Shop.Stock: every call below is to the
    // runtime library, whatever the project happens to declare.
    public class Basket // def cs.Basket
    {
        private readonly List<string> _lines = new List<string>();

        public string Save(string dir)
        {
            var ids = new List<int>();
            ids.Add(1); // cap Add -> cs.Inventory.Add
            _lines.Add("x"); // cap Add -> cs.Inventory.Add
            Console.WriteLine(dir); // cap WriteLine -> cs.Console.WriteLine
            return Path.Combine(dir, "basket.txt"); // cap Combine -> cs.Path.Combine
        }
    }
}
