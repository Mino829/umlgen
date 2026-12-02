namespace Shop.Domain
{
    public class Customer
    {
        public string Name { get; set; } = "";
        public Address[] Addresses { get; set; } = [];
        public Nullable<Address> Billing;
    }

    public struct Address
    {
        public string Street;
        public string City;
    }
}
