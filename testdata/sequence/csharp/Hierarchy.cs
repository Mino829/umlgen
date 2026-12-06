namespace Shop;

public class Base
{
    public Base(int seed) { Init(); }
    protected void Init() { }
    protected virtual void Hook() { }
}

public class Derived : Base
{
    public Derived() : base(1) { Prepare(); }
    private void Prepare() { }
    protected override void Hook() { base.Hook(); }
    public void Run() { Hook(); this.Prepare(); }
}
