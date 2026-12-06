using System.Collections.Generic;

namespace Shop;

public class Pricing
{
    public int Total(int amount, int quantity) { return Discount(amount) * quantity; }
    private int Discount(int amount) { return amount; }
}

public class Order
{
    public List<string> Lines = new List<string>();
}

public static class OrderExtensions
{
    public static int Summarize(this Order order) { return order.Lines.Count; }
}
