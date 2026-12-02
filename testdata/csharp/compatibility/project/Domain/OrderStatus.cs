namespace Shop.Domain;

public enum OrderStatus : byte
{
    Draft,
    Placed,
    Shipped = 10,
}
