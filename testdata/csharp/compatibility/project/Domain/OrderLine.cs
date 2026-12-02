using Shop.Catalog;

namespace Shop.Domain;

public record OrderLine(Product Product, int Quantity)
{
    public Money Subtotal => Product.Price with { Amount = Product.Price.Amount * Quantity };
}
