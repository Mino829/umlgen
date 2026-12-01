namespace Shop.Domain;

// The first base list entry is a base class or an interface; umlgen decides it
// from the analysed declarations, never from the I prefix.
public partial class Order : Entity, IAggregateRoot
{
    private readonly List<OrderLine> _lines = new();

    public Customer? Customer { get; private set; }
    public OrderStatus Status { get; private set; }
    public int Version { get; }

    public void Add(OrderLine line) => _lines.Add(line);

    protected override bool Validate() => _lines.Count > 0;

    public delegate void StatusChanged(Order order, OrderStatus previous);

    public sealed class Note
    {
        public string Text { get; init; } = "";
    }
}
