namespace Shop.Domain
{
    using System.Collections.Generic;

    public partial class Order : IComparable<Order>
    {
        public Money Total { get; private set; }
        private IReadOnlyList<Note> _notes = [];

        public int CompareTo(Order? other) => Total.Amount.CompareTo(other?.Total.Amount);
    }
}
