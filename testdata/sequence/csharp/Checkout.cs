using System;
using System.Threading.Tasks;

namespace Shop;

public class Checkout
{
    private readonly IRepository repository;
    private readonly Pricing pricing = new Pricing();

    public Checkout(IRepository repository) { this.repository = repository; }

    private int Input() { return 40; }
    private bool Check() { return true; }
    private void Notify(Order order) { }
    private void Reject() { }
    private void Log(string line) { }
    private void Cleanup() { }
    private void Audit() { }
    private void Done() { }
    private async Task<int> SaveAsync(Order order) { await Task.Delay(1); return 1; }

    public async Task<int> PlaceOrder(Order order, bool valid)
    {
        var total = pricing.Total(Input(), 2);
        if (valid && Check()) { Notify(order); } else { Reject(); }
        foreach (string line in order.Lines) { Log(line); }
        repository.Save(order);
        Action callback = () => Cleanup();
        callback();
        order.Summarize();
        var saved = await SaveAsync(order);
        Console.WriteLine(saved);
        Local();
        void Local() { Audit(); }
        return total;
    }

    public int Recur(int n) { return n > 0 ? Recur((int)(n - 1)) : 0; }

    public void Exceptional(Order order)
    {
        try { Notify(order); }
        catch (Exception e) { Reject(); }
        finally { Done(); }
        Cleanup();
    }

    public void Overloaded(int value) { Log("int"); }
    public void Overloaded(string value) { Log(value); }
    public void ChooseOverload() { Overloaded(1); Overloaded("x"); }
    public void UnprovenOverload() { Overloaded(Mystery()); }
}
