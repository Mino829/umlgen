using Shop.Domain;

namespace Shop.Catalog;

public class Product
{
    public required string Sku { get; init; }
    public Money Price { get; init; }
    public Dictionary<string, Product> Variants { get; } = new();
}
