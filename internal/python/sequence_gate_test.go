package python

import (
	"strings"
	"testing"
)

// TestPythonSequenceGateAmbiguityFamilies checks each ambiguity family of the
// precision gate with a proved call and a minimally changed call that the
// gate keeps unresolved. label is the label of the checked call: the target's
// path for a direct call, the written callee otherwise; candidate is a
// candidate the unproved call must keep.
func TestPythonSequenceGateAmbiguityFamilies(t *testing.T) {
	for _, c := range []struct {
		family, name string
		files        map[string]string
		entry, label string
		direct       bool
		reason       string
		candidate    string
	}{
		{
			family: "lexical", name: "stable module function",
			files: map[string]string{"a.py": "def f():\n    pass\n\ndef use():\n    f()\n"},
			entry: "use", label: "f", direct: true,
		},
		{
			family: "lexical", name: "repeated module definition",
			files: map[string]string{"a.py": "def f():\n    pass\n\ndef f():\n    pass\n\ndef use():\n    f()\n"},
			entry: "use", label: "f", reason: "rebound name", candidate: "a.f()",
		},
		{
			family: "lexical", name: "conditional definition",
			files: map[string]string{"a.py": "import sys\nif sys.argv:\n    def f():\n        pass\n\ndef use():\n    f()\n"},
			entry: "use", label: "f", reason: "conditional definition", candidate: "a.f()",
		},
		{
			family: "lexical", name: "rebinding through global",
			files: map[string]string{"a.py": "def f():\n    pass\n\ndef g():\n    pass\n\ndef swap():\n    global f\n    f = g\n\ndef use():\n    f()\n"},
			entry: "use", label: "f", reason: "rebound name",
		},
		{
			family: "lexical", name: "local alias of a function",
			files: map[string]string{"a.py": "def f():\n    pass\n\ndef use():\n    g = f\n    g()\n"},
			entry: "use", label: "f", direct: true,
		},
		{
			family: "lexical", name: "branch join of different functions",
			files: map[string]string{"a.py": "def f():\n    pass\n\ndef h():\n    pass\n\ndef use(c: bool):\n    if c:\n        g = f\n    else:\n        g = h\n    g()\n"},
			entry: "use", label: "g", reason: "unproved local",
		},
		{
			family: "lexical", name: "branch join of the same function",
			files: map[string]string{"a.py": "def f():\n    pass\n\ndef use(c: bool):\n    if c:\n        g = f\n    else:\n        g = f\n    g()\n"},
			entry: "use", label: "f", direct: true,
		},
		{
			family: "lexical", name: "nested function",
			files: map[string]string{"a.py": "def use():\n    def inner():\n        pass\n    inner()\n"},
			entry: "use", label: "use/inner", direct: true,
		},
		{
			family: "lexical", name: "nested function rebound through nonlocal",
			files: map[string]string{"a.py": "def use():\n    def inner():\n        pass\n    def swap():\n        nonlocal inner\n        inner = None\n    inner()\n"},
			entry: "use", label: "inner", reason: "rebound name",
		},
		{
			family: "lexical", name: "dynamic module namespace",
			files: map[string]string{"a.py": "def f():\n    pass\n\nglobals()['f'] = print\n\ndef use():\n    f()\n"},
			entry: "use", label: "f", reason: "dynamic namespace",
		},
		{
			family: "import", name: "aliased from-import",
			files: map[string]string{"a.py": "from b import g as h\n\ndef use():\n    h()\n", "b.py": "def g():\n    pass\n"},
			entry: "use", label: "g", direct: true,
		},
		{
			family: "import", name: "re-export through another module",
			files: map[string]string{"a.py": "from c import g\n\ndef use():\n    g()\n", "b.py": "def g():\n    pass\n", "c.py": "from b import g\n"},
			entry: "use", label: "g", direct: true,
		},
		{
			family: "import", name: "module attribute after import",
			files: map[string]string{"a.py": "import b\n\ndef use():\n    b.g()\n", "b.py": "def g():\n    pass\n"},
			entry: "use", label: "g", direct: true,
		},
		{
			family: "import", name: "monkey-patched module attribute",
			files: map[string]string{"a.py": "import b\n\ndef use():\n    b.g()\n\ndef patch():\n    b.g = print\n", "b.py": "def g():\n    pass\n"},
			entry: "use", label: "b.g", reason: "monkey patch", candidate: "b.g()",
		},
		{
			family: "import", name: "star import in the exporting module",
			files: map[string]string{"a.py": "from c import g\n\ndef use():\n    g()\n", "b.py": "def g():\n    pass\n", "c.py": "from b import g\nfrom d import *\n"},
			entry: "use", label: "g", reason: "wildcard import",
		},
		{
			family: "import", name: "import cycle",
			files: map[string]string{"a.py": "from b import g\n\ndef use():\n    g()\n", "b.py": "from c import g\n", "c.py": "from b import g\n"},
			entry: "use", label: "g", reason: "import cycle",
		},
		{
			family: "import", name: "module outside the selected sources",
			files: map[string]string{"a.py": "from lib import g\n\ndef use():\n    g()\n"},
			entry: "use", label: "g",
		},
		{
			family: "import", name: "TYPE_CHECKING-only import at run time",
			files: map[string]string{"a.py": "from typing import TYPE_CHECKING\nif TYPE_CHECKING:\n    from b import g\n\ndef use():\n    g()\n", "b.py": "def g():\n    pass\n"},
			entry: "use", label: "g", reason: "TYPE_CHECKING-only binding",
		},
		{
			family: "receiver", name: "exact construction",
			files: map[string]string{"a.py": "class Box:\n    def run(self):\n        pass\n\ndef use():\n    box = Box()\n    box.run()\n"},
			entry: "use", label: "Box.run", direct: true,
		},
		{
			family: "receiver", name: "nominal annotation",
			files: map[string]string{"a.py": "class Box:\n    def run(self):\n        pass\n\ndef use(box: Box):\n    box.run()\n"},
			entry: "use", label: "box.run", reason: "nominal receiver", candidate: "a.Box.run(self)",
		},
		{
			family: "receiver", name: "typing.final class annotation",
			files: map[string]string{"a.py": "from typing import final\n\n@final\nclass Box:\n    def run(self):\n        pass\n\ndef use(box: Box):\n    box.run()\n"},
			entry: "use", label: "Box.run", direct: true,
		},
		{
			family: "receiver", name: "final imported from an unselected module of that name",
			files: map[string]string{"a.py": "from mylib import final\n\n@final\nclass Box:\n    def run(self):\n        pass\n\ndef use():\n    Box().run()\n"},
			entry: "use", label: "Box", reason: "decorator",
		},
		{
			family: "receiver", name: "Any annotation",
			files: map[string]string{"a.py": "from typing import Any\n\ndef use(box: Any):\n    box.run()\n"},
			entry: "use", label: "box.run", reason: "Any annotation",
		},
		{
			family: "receiver", name: "optional annotation",
			files: map[string]string{"a.py": "from typing import Optional\n\nclass Box:\n    def run(self):\n        pass\n\ndef use(box: Optional[Box]):\n    box.run()\n"},
			entry: "use", label: "box.run", reason: "union or optional",
		},
		{
			family: "receiver", name: "union with None",
			files: map[string]string{"a.py": "class Box:\n    def run(self):\n        pass\n\ndef use(box: Box | None):\n    box.run()\n"},
			entry: "use", label: "box.run", reason: "union or optional",
		},
		{
			family: "receiver", name: "type variable",
			files: map[string]string{"a.py": "from typing import TypeVar\nT = TypeVar('T')\n\ndef use(box: T):\n    box.run()\n"},
			entry: "use", label: "box.run", reason: "type variable",
		},
		{
			family: "receiver", name: "missing annotation",
			files: map[string]string{"a.py": "def use(box):\n    box.run()\n"},
			entry: "use", label: "box.run", reason: "missing annotation",
		},
		{
			family: "receiver", name: "exact class qualifier",
			files: map[string]string{"a.py": "class Box:\n    @staticmethod\n    def make():\n        pass\n\ndef use():\n    Box.make()\n"},
			entry: "use", label: "Box.make", direct: true,
		},
		{
			family: "receiver", name: "cls in a classmethod",
			files: map[string]string{"a.py": "class Box:\n    @classmethod\n    def make(cls):\n        cls.build()\n    @classmethod\n    def build(cls):\n        pass\n"},
			entry: "Box.make", label: "cls.build", reason: "nominal receiver", candidate: "a.Box.build(cls)",
		},
		{
			family: "receiver", name: "exact self attribute assigned in this body",
			files: map[string]string{"a.py": "from typing import final\n\nclass Part:\n    def run(self):\n        pass\n\n@final\nclass Box:\n    def use(self):\n        self.part = Part()\n        self.part.run()\n"},
			entry: "Box.use", label: "Part.run", direct: true,
		},
		{
			family: "receiver", name: "self attribute after an intervening call",
			files: map[string]string{"a.py": "class Part:\n    def run(self):\n        pass\n\nclass Box:\n    def use(self):\n        self.part = Part()\n        print()\n        self.part.run()\n"},
			entry: "Box.use", label: "self.part.run",
		},
		{
			family: "attribute", name: "class attribute assignment shadows the method",
			files: map[string]string{"a.py": "class Box:\n    def run(self):\n        pass\n\nBox.run = print\n\ndef use():\n    Box().run()\n"},
			entry: "use", label: "Box().run", reason: "monkey patch",
		},
		{
			family: "attribute", name: "setattr with a computed name",
			files: map[string]string{"a.py": "class Box:\n    def run(self):\n        pass\n\ndef use(name: str):\n    setattr(Box, name, print)\n    Box().run()\n"},
			entry: "use", label: "Box().run", reason: "monkey patch",
		},
		{
			family: "attribute", name: "__getattribute__ hook",
			files: map[string]string{"a.py": "class Box:\n    def __getattribute__(self, name):\n        return print\n    def run(self):\n        pass\n\ndef use():\n    Box().run()\n"},
			entry: "use", label: "Box().run", reason: "attribute lookup hook",
		},
		{
			family: "decorator", name: "arbitrary function decorator",
			files: map[string]string{"a.py": "def deco(f):\n    return f\n\n@deco\ndef f():\n    pass\n\ndef use():\n    f()\n"},
			entry: "use", label: "f", reason: "decorator", candidate: "a.f()",
		},
		{
			family: "decorator", name: "shadowed staticmethod",
			files: map[string]string{"a.py": "def staticmethod(f):\n    return f\n\nclass Box:\n    @staticmethod\n    def make():\n        pass\n\ndef use():\n    Box.make()\n"},
			entry: "use", label: "Box.make", reason: "decorator",
		},
		{
			family: "decorator", name: "overload stubs with an implementation",
			files: map[string]string{"a.py": "from typing import overload\n\n@overload\ndef f(x: int) -> int: ...\n@overload\ndef f(x: str) -> str: ...\ndef f(x):\n    return x\n\ndef use():\n    f(1)\n"},
			entry: "use", label: "f", direct: true,
		},
		{
			family: "decorator", name: "overload stubs only",
			files: map[string]string{"a.py": "from typing import overload\n\n@overload\ndef f(x: int) -> int: ...\n\ndef use():\n    f(1)\n"},
			entry: "use", label: "f", reason: "overload stub",
		},
		{
			family: "property", name: "getter on an exact receiver",
			files: map[string]string{"a.py": "class Box:\n    @property\n    def size(self) -> int:\n        return 1\n\ndef use():\n    Box().size\n"},
			entry: "use", label: "Box.size.get", direct: true,
		},
		{
			family: "property", name: "getter on a nominal receiver",
			files: map[string]string{"a.py": "class Box:\n    @property\n    def size(self) -> int:\n        return 1\n\ndef use(box: Box):\n    box.size\n"},
			entry: "use", label: "Box.size.get", reason: "nominal receiver", candidate: "a.Box.size.get(self)",
		},
		{
			family: "callable instance", name: "exact __call__",
			files: map[string]string{"a.py": "class Box:\n    def __call__(self):\n        pass\n\ndef use():\n    box = Box()\n    box()\n"},
			entry: "use", label: "Box.__call__", direct: true,
		},
		{
			family: "callable instance", name: "nominal __call__",
			files: map[string]string{"a.py": "class Box:\n    def __call__(self):\n        pass\n\ndef use(box: Box):\n    box()\n"},
			entry: "use", label: "box", reason: "nominal receiver", candidate: "a.Box.__call__(self)",
		},
		{
			family: "constructor", name: "ordinary construction",
			files: map[string]string{"a.py": "class Box:\n    def __init__(self, size: int):\n        pass\n\ndef use():\n    Box(1)\n"},
			entry: "use", label: "Box.__init__", direct: true,
		},
		{
			family: "constructor", name: "metaclass",
			files: map[string]string{"a.py": "class Meta(type):\n    pass\n\nclass Box(metaclass=Meta):\n    def __init__(self):\n        pass\n\ndef use():\n    Box()\n"},
			entry: "use", label: "Box", reason: "metaclass", candidate: "a.Box.__init__(self)",
		},
		{
			family: "constructor", name: "custom __new__",
			files: map[string]string{"a.py": "class Box:\n    def __new__(cls):\n        return object()\n    def __init__(self):\n        pass\n\ndef use():\n    Box()\n"},
			entry: "use", label: "Box", reason: "custom __new__",
		},
		{
			family: "constructor", name: "base outside the selected sources",
			files: map[string]string{"a.py": "from lib import Base\n\nclass Box(Base):\n    def __init__(self):\n        pass\n\ndef use():\n    Box()\n"},
			entry: "use", label: "Box", reason: "unproved MRO",
		},
		{
			family: "constructor", name: "Protocol class",
			files: map[string]string{"a.py": "from typing import Protocol\n\nclass Port(Protocol):\n    def __init__(self):\n        pass\n\ndef use():\n    Port()\n"},
			entry: "use", label: "Port", reason: "protocol",
		},
		{
			family: "MRO", name: "diamond follows C3",
			files: map[string]string{"a.py": "class A:\n    def run(self):\n        pass\nclass B(A):\n    pass\nclass C(A):\n    def run(self):\n        pass\nclass D(B, C):\n    pass\n\ndef use():\n    D().run()\n"},
			entry: "use", label: "C.run", direct: true,
		},
		{
			family: "MRO", name: "inconsistent order",
			files: map[string]string{"a.py": "class A:\n    def run(self):\n        pass\nclass B(A):\n    pass\nclass C(A, B):\n    pass\n\ndef use():\n    C().run()\n"},
			entry: "use", label: "C", reason: "unproved MRO",
		},
		{
			family: "super", name: "final class",
			files: map[string]string{"a.py": "from typing import final\n\nclass A:\n    def run(self):\n        pass\n\n@final\nclass B(A):\n    def run(self):\n        super().run()\n"},
			entry: "B.run", label: "A.run", direct: true,
		},
		{
			family: "super", name: "nominal self",
			files: map[string]string{"a.py": "class A:\n    def run(self):\n        pass\n\nclass B(A):\n    def run(self):\n        super().run()\n"},
			entry: "B.run", label: "super().run", reason: "super from nominal self", candidate: "a.A.run(self)",
		},
		{
			family: "super", name: "shadowed super",
			files: map[string]string{"a.py": "from typing import final\n\ndef super():\n    pass\n\nclass A:\n    def run(self):\n        pass\n\n@final\nclass B(A):\n    def run(self):\n        super().run()\n"},
			entry: "B.run", label: "super().run",
		},
		{
			family: "private name", name: "mangled member of the calling class",
			files: map[string]string{"a.py": "class Box:\n    def use(self):\n        self.__step()\n    def __step(self):\n        pass\n"},
			entry: "Box.use", label: "Box.__step", direct: true,
		},
		{
			family: "private name", name: "subclass sharing the simple name",
			files: map[string]string{"a.py": "class Box:\n    def use(self):\n        self.__step()\n    def __step(self):\n        pass\n", "b.py": "import a\n\nclass Box(a.Box):\n    def _Box__step(self):\n        pass\n"},
			entry: "Box.use", label: "self.__step", reason: "name mangling",
		},
		{
			family: "protocol", name: "Protocol member",
			files: map[string]string{"a.py": "from typing import Protocol\n\nclass Port(Protocol):\n    def send(self) -> None: ...\n\nclass Impl(Port):\n    def send(self) -> None:\n        pass\n\ndef use(port: Port):\n    port.send()\n"},
			entry: "use", label: "port.send", reason: "nominal receiver", candidate: "a.Impl.send(self)",
		},
		{
			family: "protocol", name: "abstract method on an exact receiver",
			files: map[string]string{"a.py": "from abc import ABC, abstractmethod\n\nclass Base(ABC):\n    @abstractmethod\n    def run(self): ...\n\ndef use():\n    Base().run()\n"},
			entry: "use", label: "Base", reason: "abstract method",
		},
		{
			family: "arguments", name: "fitting arguments",
			files: map[string]string{"a.py": "def f(a, b=1, *, c):\n    pass\n\ndef use():\n    f(1, c=2)\n"},
			entry: "use", label: "f", direct: true,
		},
		{
			family: "arguments", name: "too many positional arguments",
			files: map[string]string{"a.py": "def f(a):\n    pass\n\ndef use():\n    f(1, 2)\n"},
			entry: "use", label: "f", reason: "argument shape", candidate: "a.f(a)",
		},
		{
			family: "arguments", name: "unknown keyword",
			files: map[string]string{"a.py": "def f(a):\n    pass\n\ndef use():\n    f(b=1)\n"},
			entry: "use", label: "f", reason: "argument shape",
		},
		{
			family: "arguments", name: "unpacked arguments",
			files: map[string]string{"a.py": "def f(a):\n    pass\n\ndef use(xs: list):\n    f(*xs)\n"},
			entry: "use", label: "f", reason: "argument shape",
		},
		{
			family: "asyncio", name: "canonical create_task",
			files: map[string]string{"a.py": "import asyncio\n\nasync def job():\n    pass\n\nasync def use():\n    asyncio.create_task(job())\n"},
			entry: "use", label: "asyncio.create_task",
		},
		{
			family: "asyncio", name: "selected module named asyncio",
			files: map[string]string{"a.py": "import asyncio\n\ndef use():\n    asyncio.create_task(1)\n", "asyncio.py": "def create_task(x):\n    pass\n"},
			entry: "use", label: "create_task", direct: true,
		},
		{
			family: "asyncio", name: "awaited coroutine",
			files: map[string]string{"a.py": "async def job():\n    pass\n\nasync def use():\n    await job()\n"},
			entry: "use", label: "job", direct: true,
		},
		{
			family: "decorator", name: "nested class named like its module decorator",
			files: map[string]string{"a.py": "def deco(cls):\n    return cls\n\nclass Outer:\n    @deco\n    class deco:\n        def run(self):\n            pass\n    def use(self):\n        Outer.deco()\n"},
			entry: "Outer.use", label: "Outer.deco", reason: "decorator",
		},
		{
			family: "import", name: "monkey patch before a local from-import",
			files: map[string]string{"a.py": "import b\n\ndef patch():\n    b.g = print\n\ndef use():\n    from b import g\n    g()\n", "b.py": "def g():\n    pass\n"},
			entry: "use", label: "g", reason: "monkey patch", candidate: "b.g()",
		},
		{
			family: "import", name: "setattr on the exporting module",
			files: map[string]string{"a.py": "import b\nfrom b import g\n\nsetattr(b, 'g', print)\n\ndef use():\n    g()\n", "b.py": "def g():\n    pass\n"},
			entry: "use", label: "g", reason: "monkey patch", candidate: "b.g()",
		},
		{
			family: "import", name: "unconditional submodule import",
			files: map[string]string{"a.py": "import pkg.sub\n\ndef use():\n    pkg.sub.run()\n", "pkg/__init__.py": "", "pkg/sub.py": "def run():\n    pass\n"},
			entry: "use", label: "run", direct: true,
		},
		{
			family: "import", name: "conditional submodule import",
			files: map[string]string{"a.py": "import sys\nimport pkg\nif sys.argv:\n    import pkg.sub as unused\n\ndef use():\n    pkg.sub.run()\n", "pkg/__init__.py": "", "pkg/sub.py": "def run():\n    pass\n"},
			entry: "use", label: "pkg.sub.run", reason: "unproved import",
		},
		{
			family: "import", name: "submodule imported only in an unrelated function",
			files: map[string]string{"a.py": "import pkg\n\ndef load():\n    import pkg.sub\n\ndef use():\n    pkg.sub.run()\n", "pkg/__init__.py": "", "pkg/sub.py": "def run():\n    pass\n"},
			entry: "use", label: "pkg.sub.run", reason: "unproved import",
		},
		{
			family: "receiver", name: "self attribute fact of the sibling branch",
			files: map[string]string{"a.py": "from typing import final\n\nclass A:\n    def run(self):\n        pass\n\nclass B:\n    def run(self):\n        pass\n\n@final\nclass Box:\n    def use(self, flag: bool):\n        self.part = B()\n        if flag:\n            self.part = A()\n        else:\n            self.part.run()\n"},
			entry: "Box.use", label: "B.run", direct: true,
		},
		{
			family: "final", name: "typing.final class with a visible subclass",
			files: map[string]string{"a.py": "from typing import final\n\n@final\nclass Box:\n    def run(self):\n        pass\n\nclass Sub(Box):\n    def run(self):\n        pass\n\ndef use(box: Box):\n    box.run()\n"},
			entry: "use", label: "box.run", reason: "nominal receiver", candidate: "a.Sub.run(self)",
		},
		{
			family: "final", name: "typing.final method",
			files: map[string]string{"a.py": "from typing import final\n\nclass Box:\n    @final\n    def run(self):\n        pass\n\ndef use(box: Box):\n    box.run()\n"},
			entry: "use", label: "Box.run", direct: true,
		},
		{
			family: "final", name: "typing.final method with a visible override",
			files: map[string]string{"a.py": "from typing import final\n\nclass Box:\n    @final\n    def run(self):\n        pass\n\nclass Sub(Box):\n    def run(self):\n        pass\n\ndef use(box: Box):\n    box.run()\n"},
			entry: "use", label: "box.run", reason: "nominal receiver", candidate: "a.Sub.run(self)",
		},
		{
			family: "constructor", name: "assigned __new__",
			files: map[string]string{"a.py": "class Other:\n    pass\n\nclass C:\n    def run(self):\n        pass\n\nC.__new__ = staticmethod(lambda cls: Other())\n\ndef use():\n    C().run()\n"},
			entry: "use", label: "C().run", reason: "monkey patch",
		},
		{
			family: "MRO", name: "assigned __bases__",
			files: map[string]string{"a.py": "class A:\n    def run(self):\n        pass\n\nclass B:\n    def run(self):\n        pass\n\nclass C(A):\n    pass\n\nC.__bases__ = (B,)\n\ndef use():\n    C().run()\n"},
			entry: "use", label: "C().run", reason: "monkey patch",
		},
		{
			family: "MRO", name: "__bases__ rewritten through setattr",
			files: map[string]string{"a.py": "class A:\n    def run(self):\n        pass\n\nclass B:\n    def run(self):\n        pass\n\nclass C(A):\n    pass\n\nsetattr(C, '__bases__', (B,))\n\ndef use():\n    C().run()\n"},
			entry: "use", label: "C().run", reason: "monkey patch",
		},
		{
			family: "property", name: "setter on an exact receiver",
			files: map[string]string{"a.py": "class C:\n    @property\n    def value(self) -> int:\n        return 1\n    @value.setter\n    def value(self, v: int) -> None:\n        pass\n\ndef use():\n    C().value = 1\n"},
			entry: "use", label: "C.value.set", direct: true,
		},
		{
			family: "property", name: "setter wrapped below its accessor decorator",
			files: map[string]string{"a.py": "def wrap(f):\n    return f\n\nclass C:\n    @property\n    def value(self) -> int:\n        return 1\n    @value.setter\n    @wrap\n    def value(self, v: int) -> None:\n        pass\n\ndef use():\n    C().value = 1\n"},
			entry: "use", label: "C.value.set", reason: "decorator", candidate: "a.C.value.set(self,v)",
		},
		{
			family: "property", name: "setter behind a __setattr__ hook",
			files: map[string]string{"a.py": "class C:\n    def __setattr__(self, name, value):\n        pass\n    @property\n    def value(self) -> int:\n        return 1\n    @value.setter\n    def value(self, v: int) -> None:\n        pass\n\ndef use():\n    C().value = 1\n"},
			entry: "use", label: "C.value.set", reason: "attribute lookup hook", candidate: "a.C.value.set(self,v)",
		},
		{
			family: "lexical", name: "TYPE_CHECKING that is a module variable",
			files: map[string]string{"a.py": "TYPE_CHECKING = True\n\ndef f():\n    pass\n\nif TYPE_CHECKING:\n    def f():\n        pass\n\ndef use():\n    f()\n"},
			entry: "use", label: "f", reason: "rebound name",
		},
		{
			family: "lexical", name: "annotation-only local shadows the global",
			files: map[string]string{"a.py": "def f():\n    pass\n\ndef use():\n    f()\n    f: object\n"},
			entry: "use", label: "f", reason: "unproved local",
		},
		{
			family: "arguments", name: "keyword naming the implicit receiver",
			files: map[string]string{"a.py": "class C:\n    def f(self, **kw):\n        pass\n\ndef use():\n    C().f(self=1)\n"},
			entry: "use", label: "C().f", reason: "argument shape", candidate: "a.C.f(self,**kw)",
		},
		{
			family: "arguments", name: "keyword for a positional-only parameter",
			files: map[string]string{"a.py": "def f(a, /, **kw):\n    pass\n\ndef use():\n    f(a=1)\n"},
			entry: "use", label: "f", reason: "argument shape",
		},
		{
			family: "arguments", name: "positional-only parameter and a same-named keyword in **kwargs",
			files: map[string]string{"a.py": "def f(a, /, **kw):\n    pass\n\ndef use():\n    f(1, a=2)\n"},
			entry: "use", label: "f", direct: true,
		},
		{
			family: "import", name: "monkey patch of a global called from its own module",
			files: map[string]string{"a.py": "def f():\n    pass\n\ndef use():\n    f()\n", "b.py": "import a\n\ndef replacement():\n    pass\n\na.f = replacement\na.use()\n"},
			entry: "use", label: "f", reason: "monkey patch", candidate: "a.f()",
		},
		{
			family: "asyncio", name: "patched create_task",
			files: map[string]string{"a.py": "import asyncio\n\nasync def job():\n    pass\n\nasync def use():\n    asyncio.create_task(job())\n\nasyncio.create_task = lambda coro: None\n"},
			entry: "use", label: "asyncio.create_task", reason: "monkey patch",
		},
		{
			family: "final", name: "patched typing.final",
			files: map[string]string{"a.py": "from typing import final\nimport typing\n\ntyping.final = lambda f: f\n\nclass Box:\n    @final\n    def run(self):\n        pass\n\ndef use(box: Box):\n    box.run()\n"},
			entry: "use", label: "box.run", reason: "nominal receiver",
		},
		{
			family: "decorator", name: "class-body import after the decorator",
			files: map[string]string{"a.py": "def wrap(f):\n    return lambda self: None\n\nclass C:\n    @wrap\n    def run(self):\n        pass\n    from typing import final as wrap\n\ndef use():\n    C().run()\n"},
			entry: "use", label: "C().run", reason: "decorator", candidate: "a.C.run(self)",
		},
		{
			family: "decorator", name: "class-body import before the decorator",
			files: map[string]string{"a.py": "def wrap(f):\n    return lambda self: None\n\nclass C:\n    from typing import final as wrap\n    @wrap\n    def run(self):\n        pass\n\ndef use(c: C):\n    c.run()\n"},
			entry: "use", label: "C.run", direct: true,
		},
		{
			family: "receiver", name: "self attribute on a nominal self",
			files: map[string]string{"a.py": "class Part:\n    def run(self):\n        pass\n\nclass Other:\n    def run(self):\n        pass\n\nclass Base:\n    def use(self):\n        self.part = Part()\n        self.part.run()\n\nclass Child(Base):\n    @property\n    def part(self):\n        return Other()\n    @part.setter\n    def part(self, value):\n        pass\n"},
			entry: "Base.use", label: "self.part.run", reason: "unproved variable",
		},
		{
			family: "receiver", name: "__class__ reassigned",
			files: map[string]string{"a.py": "class A:\n    def run(self):\n        pass\n\nclass B:\n    def run(self):\n        pass\n\ndef use():\n    x = A()\n    x.__class__ = B\n    x.run()\n"},
			entry: "use", label: "x.run", reason: "__class__ assignment", candidate: "a.A.run(self)",
		},
		{
			family: "final", name: "typing.final method overridden through an earlier base",
			files: map[string]string{"a.py": "from typing import final\n\nclass Base:\n    @final\n    def run(self):\n        pass\n\nclass Mixin:\n    def run(self):\n        pass\n\nclass Child(Mixin, Base):\n    pass\n\ndef use(x: Base):\n    x.run()\n"},
			entry: "use", label: "x.run", reason: "nominal receiver",
		},
		{
			family: "private name", name: "differently named subclass spelling the mangled name",
			files: map[string]string{"a.py": "class Base:\n    def use(self):\n        self.__step()\n    def __step(self):\n        pass\n\nclass Child(Base):\n    def _Base__step(self):\n        pass\n"},
			entry: "Base.use", label: "self.__step", reason: "name mangling",
		},
		{
			family: "private name", name: "class-qualified private access inside the class",
			files: map[string]string{"a.py": "class C:\n    @staticmethod\n    def __step():\n        pass\n    def use(self):\n        C.__step()\n"},
			entry: "C.use", label: "C.__step", direct: true,
		},
		{
			family: "private name", name: "unmangled class-qualified access from module code",
			files: map[string]string{"a.py": "class C:\n    @staticmethod\n    def __step():\n        pass\n\ndef use():\n    C.__step()\n"},
			entry: "use", label: "C.__step", reason: "missing member",
		},
		{
			family: "MRO", name: "subscripted Generic base",
			files: map[string]string{"a.py": "from typing import Generic, TypeVar\nT = TypeVar('T')\n\nclass Box(Generic[T]):\n    def run(self):\n        pass\n\nclass Child(Box[int]):\n    pass\n\ndef use():\n    Child().run()\n"},
			entry: "use", label: "Box.run", direct: true,
		},
		{
			family: "MRO", name: "subscripted base with __class_getitem__",
			files: map[string]string{"a.py": "class Other:\n    def run(self):\n        pass\n\nclass Alias:\n    def __class_getitem__(cls, item):\n        return Other\n    def run(self):\n        pass\n\nclass Child(Alias[int]):\n    pass\n\ndef use():\n    Child().run()\n"},
			entry: "use", label: "Child().run", reason: "unproved MRO",
		},
		{
			family: "lexical", name: "walrus in a failed match guard",
			files: map[string]string{"a.py": "def first():\n    pass\n\ndef second():\n    pass\n\ndef use(x: int):\n    f = first\n    match x:\n        case _ if (f := second) is None:\n            pass\n        case _:\n            f()\n"},
			entry: "use", label: "f", reason: "unproved local",
		},
		{
			family: "lexical", name: "walrus in a comprehension inside a loop",
			files: map[string]string{"a.py": "def first():\n    pass\n\ndef second():\n    pass\n\ndef use(xs: list):\n    f = first\n    for _ in xs:\n        f()\n        [(f := second) for _ in (0,)]\n"},
			entry: "use", label: "f", reason: "unproved local",
		},
		{
			family: "lexical", name: "bare name in a nested-class method skips every class body",
			files: map[string]string{"a.py": "def helper():\n    pass\n\nclass Outer:\n    def helper(self):\n        pass\n    class Inner:\n        def use(self):\n            helper()\n"},
			entry: "Outer.Inner.use", label: "helper", direct: true,
		},
		{
			family: "lexical", name: "bare name bound only in the outer class body",
			files: map[string]string{"a.py": "class Outer:\n    def helper(self):\n        pass\n    class Inner:\n        def use(self):\n            helper()\n"},
			entry: "Outer.Inner.use", label: "helper", reason: "undefined name",
		},
		{
			family: "lexical", name: "call in an eager comprehension",
			files: map[string]string{"a.py": "def first():\n    pass\n\ndef use():\n    f = first\n    [f() for _ in (0, 1)]\n"},
			entry: "use", label: "first", direct: true,
		},
		{
			family: "lexical", name: "walrus carried to the next comprehension iteration",
			files: map[string]string{"a.py": "def first():\n    pass\n\ndef second():\n    pass\n\ndef use():\n    f = first\n    [(f(), (f := second)) for _ in (0, 1)]\n"},
			entry: "use", label: "f", reason: "unproved local",
		},
		{
			family: "lexical", name: "walrus in an operand every comparison evaluates",
			files: map[string]string{"a.py": "def first():\n    pass\n\ndef second():\n    pass\n\ndef use():\n    f = first\n    0 > (f := second)\n    f()\n"},
			entry: "use", label: "second", direct: true,
		},
		{
			family: "lexical", name: "walrus in a chained comparison operand that may be skipped",
			files: map[string]string{"a.py": "def first():\n    pass\n\ndef second():\n    pass\n\ndef use():\n    f = first\n    0 > 1 < (f := second)\n    f()\n"},
			entry: "use", label: "f", reason: "unproved local",
		},
		{
			family: "MRO", name: "base read through a class whose bases resolve later",
			files: map[string]string{
				"a.py": "from b import Outer\n\nclass Ref(Outer.Nested):\n    pass\n\ndef use():\n    Outer().run()\n",
				"b.py": "class Base:\n    pass\n\nclass Outer(Base):\n    class Nested:\n        pass\n    def run(self):\n        pass\n",
			},
			entry: "use", label: "Outer.run", direct: true,
		},
		{
			family: "MRO", name: "inherited __new__ behind a base resolved later",
			files: map[string]string{
				"a.py": "from b import Outer\n\nclass Ref(Outer.Nested):\n    pass\n\ndef use():\n    Outer().run()\n",
				"b.py": "class Other:\n    def run(self):\n        pass\n\nclass Base:\n    def __new__(cls):\n        return Other()\n\nclass Outer(Base):\n    class Nested:\n        pass\n    def run(self):\n        pass\n",
			},
			entry: "use", label: "Outer().run", reason: "custom __new__",
		},
		{
			family: "MRO", name: "parenthesized subscripted Generic base",
			files: map[string]string{"a.py": "from typing import Generic, TypeVar\nT = TypeVar('T')\n\nclass Box(Generic[T]):\n    def run(self):\n        pass\n\nclass Child((Box[int])):\n    pass\n\ndef use():\n    Child().run()\n"},
			entry: "use", label: "Box.run", direct: true,
		},
		{
			family: "MRO", name: "parenthesized subscripted base with __class_getitem__",
			files: map[string]string{"a.py": "class Other:\n    def run(self):\n        pass\n\nclass Alias:\n    def __class_getitem__(cls, item):\n        return Other\n    def run(self):\n        pass\n\nclass Child((Alias[int])):\n    pass\n\ndef use():\n    Child().run()\n"},
			entry: "use", label: "Child().run", reason: "unproved MRO",
		},
		{
			family: "import", name: "submodules of a namespace package",
			files: map[string]string{
				"pyproject.toml":          "",
				"app/services/billing.py": "def charge():\n    pass\n",
				"app/main.py":             "from app.services import billing\n\ndef checkout():\n    billing.charge()\n",
			},
			entry: "checkout", label: "charge", direct: true,
		},
		{
			family: "import", name: "missing submodule of a namespace package",
			files: map[string]string{
				"pyproject.toml":          "",
				"app/services/billing.py": "def charge():\n    pass\n",
				"app/main.py":             "from app.services import shipping\n\ndef checkout():\n    shipping.send()\n",
			},
			entry: "checkout", label: "shipping.send", reason: "unproved import",
		},
		{
			family: "import", name: "one package bound by several dotted imports",
			files: map[string]string{
				"pyproject.toml": "",
				"a/__init__.py":  "",
				"a/b.py":         "def run():\n    pass\n",
				"a/c.py":         "def other():\n    pass\n",
				"main.py":        "import a.b\nimport a.c\n\ndef use():\n    a.b.run()\n",
			},
			entry: "use", label: "run", direct: true,
		},
		{
			family: "import", name: "one name bound to two different modules",
			files: map[string]string{
				"pyproject.toml": "",
				"a/__init__.py":  "",
				"a/b.py":         "def run():\n    pass\n",
				"a/c.py":         "def run():\n    pass\n",
				"main.py":        "import a.b as m\nimport a.c as m\n\ndef use():\n    m.run()\n",
			},
			entry: "use", label: "m.run", reason: "rebound name",
		},
		{
			family: "import", name: "patched package submodule attribute",
			files: map[string]string{"a.py": "import pkg.sub\n\ndef use():\n    pkg.sub.run()\n\npkg.sub = None\n", "pkg/__init__.py": "", "pkg/sub.py": "def run():\n    pass\n"},
			entry: "use", label: "pkg.sub.run", reason: "monkey patch",
		},
		{
			family: "constructor", name: "nested class through its outer class",
			files: map[string]string{"a.py": "class Outer:\n    class Nested:\n        def __init__(self):\n            pass\n\ndef use():\n    Outer.Nested()\n"},
			entry: "use", label: "Outer.Nested.__init__", direct: true,
		},
		{
			family: "constructor", name: "nested class replaced on its outer class",
			files: map[string]string{"a.py": "class Replacement:\n    pass\n\nclass Outer:\n    class Nested:\n        def __init__(self):\n            pass\n\nOuter.Nested = Replacement\n\ndef use():\n    Outer.Nested()\n"},
			entry: "use", label: "Outer.Nested", reason: "monkey patch", candidate: "a.Outer.Nested.__init__(self)",
		},
		{
			family: "constructor", name: "nested class through a nominal instance",
			files: map[string]string{"a.py": "class Outer:\n    class Nested:\n        def __init__(self):\n            pass\n\ndef use(o: Outer):\n    o.Nested()\n"},
			entry: "use", label: "o.Nested", reason: "nominal receiver",
		},
		{
			family: "attribute", name: "setattr of another attribute",
			files: map[string]string{"a.py": "class C:\n    def run(self):\n        pass\n\nsetattr(C, 'other', 1)\n\ndef use():\n    C().run()\n"},
			entry: "use", label: "C.run", direct: true,
		},
		{
			family: "attribute", name: "setattr with a computed name on an instance",
			files: map[string]string{"a.py": "class Box:\n    def run(self):\n        pass\n\ndef fill(target, name):\n    setattr(target, name, 1)\n\ndef use():\n    Box().run()\n"},
			entry: "use", label: "Box.run", direct: true,
		},
		{
			family: "attribute", name: "setattr with a computed name on a type[...] parameter",
			files: map[string]string{"a.py": "class Box:\n    def run(self):\n        pass\n\ndef fill(target: type[Box], name):\n    setattr(target, name, 1)\n\ndef use():\n    Box().run()\n"},
			entry: "use", label: "Box().run", reason: "monkey patch",
		},
		{
			family: "attribute", name: "setattr through module builtins",
			files: map[string]string{"a.py": "import builtins\n\nclass C:\n    def run(self):\n        pass\n\ndef r(self):\n    pass\n\nbuiltins.setattr(C, 'run', r)\n\ndef use():\n    C().run()\n"},
			entry: "use", label: "C().run", reason: "monkey patch", candidate: "a.C.run(self)",
		},
		{
			family: "attribute", name: "setattr imported under an alias",
			files: map[string]string{"a.py": "from builtins import setattr as patch\n\nclass C:\n    def run(self):\n        pass\n\ndef r(self):\n    pass\n\npatch(C, 'run', r)\n\ndef use():\n    C().run()\n"},
			entry: "use", label: "C().run", reason: "monkey patch", candidate: "a.C.run(self)",
		},
		{
			family: "attribute", name: "instance attribute written through self of an unrelated class",
			files: map[string]string{"a.py": "def run():\n    pass\n\nclass Other:\n    def __init__(self):\n        self.run = None\n\ndef use():\n    run()\n"},
			entry: "use", label: "run", direct: true,
		},
		{
			family: "attribute", name: "assigned __getattribute__",
			files: map[string]string{"a.py": "class C:\n    def run(self):\n        pass\n\nC.__getattribute__ = lambda self, name: None\n\ndef use():\n    C().run()\n"},
			entry: "use", label: "C().run", reason: "monkey patch", candidate: "a.C.run(self)",
		},
		{
			family: "property", name: "setter after an assigned __setattr__",
			files: map[string]string{"a.py": "class C:\n    @property\n    def value(self) -> int:\n        return 1\n    @value.setter\n    def value(self, v: int) -> None:\n        pass\n\nC.__setattr__ = lambda self, n, v: None\n\ndef use():\n    C().value = 1\n"},
			entry: "use", label: "C.value.set", reason: "monkey patch", candidate: "a.C.value.set(self,v)",
		},
		{
			family: "property", name: "getter with an instance write through self",
			files: map[string]string{"a.py": "class C:\n    @property\n    def value(self) -> int:\n        return 1\n    @value.setter\n    def value(self, v: int) -> None:\n        pass\n    def reset(self):\n        self.value = 0\n\ndef use():\n    C().value\n"},
			entry: "use", label: "C.value.get", direct: true,
		},
		{
			family: "property", name: "getter with an instance write through a constructed local",
			files: map[string]string{"a.py": "class C:\n    @property\n    def value(self) -> int:\n        return 1\n    @value.setter\n    def value(self, v: int) -> None:\n        pass\n\ndef use():\n    c = C()\n    c.value = 1\n    C().value\n"},
			entry: "use", label: "C.value.get", direct: true,
		},
		{
			family: "property", name: "property replaced through a parameter",
			files: map[string]string{"a.py": "class C:\n    @property\n    def value(self) -> int:\n        return 1\n\ndef repl(self):\n    return 2\n\ndef patch(typ):\n    typ.value = property(repl)\n\ndef use():\n    patch(C)\n    C().value\n"},
			entry: "use", label: "C.value.get", reason: "monkey patch", candidate: "a.C.value.get(self)",
		},
		{
			family: "receiver", name: "annotation agreeing with an exact value",
			files: map[string]string{"a.py": "class A:\n    def run(self):\n        pass\n\ndef use():\n    x: A = A()\n    x.run()\n"},
			entry: "use", label: "A.run", direct: true,
		},
		{
			family: "receiver", name: "annotation contradicting an exact value",
			files: map[string]string{"a.py": "from typing import final\n\n@final\nclass A:\n    def run(self):\n        pass\n\nclass B:\n    def run(self):\n        pass\n\ndef use():\n    x: A = B()\n    x.run()\n"},
			entry: "use", label: "x.run", reason: "unproved variable",
		},
		{
			family: "receiver", name: "__class__ assigned through self of an unrelated class",
			files: map[string]string{"a.py": "class A:\n    def run(self):\n        pass\n\nclass Y:\n    pass\n\nclass Z:\n    def morph(self):\n        self.__class__ = Y\n\ndef use():\n    x = A()\n    x.run()\n"},
			entry: "use", label: "A.run", direct: true,
		},
		{
			family: "asyncio", name: "awaited result of an async factory",
			files: map[string]string{"a.py": "from typing import final\n\n@final\nclass Ticket:\n    def run(self):\n        pass\n\nasync def make() -> Ticket:\n    return Ticket()\n\nasync def use():\n    (await make()).run()\n"},
			entry: "use", label: "Ticket.run", direct: true,
		},
		{
			family: "asyncio", name: "awaited result of a synchronous factory",
			files: map[string]string{"a.py": "from typing import final\n\n@final\nclass Ticket:\n    def __await__(self):\n        yield\n    def run(self):\n        pass\n\ndef make() -> Ticket:\n    return Ticket()\n\nasync def use():\n    (await make()).run()\n"},
			entry: "use", label: "(await make()).run", reason: "dynamic expression",
		},
		{
			family: "super", name: "classmethod of a final class",
			files: map[string]string{"a.py": "from typing import final\n\nclass Base:\n    @classmethod\n    def build(cls):\n        pass\n\n@final\nclass Sub(Base):\n    @classmethod\n    def build(cls):\n        super().build()\n"},
			entry: "Sub.build", label: "Base.build", direct: true,
		},
		{
			family: "super", name: "classmethod of a nominal class",
			files: map[string]string{"a.py": "class Base:\n    @classmethod\n    def build(cls):\n        pass\n\nclass Sub(Base):\n    @classmethod\n    def build(cls):\n        super().build()\n"},
			entry: "Sub.build", label: "super().build", reason: "super from nominal self", candidate: "a.Base.build(cls)",
		},
	} {
		t.Run(c.family+"/"+c.name, func(t *testing.T) {
			p := analyzePython(t, c.files)
			_, pkg := c.files["pkg/__init__.py"]
			if _, project := c.files["pyproject.toml"]; pkg || project {
				// Package names come from marker files on disk.
				p = analyzePythonOnDisk(t, c.files)
			}
			e := callLabeled(t, byLocal(t, p, c.entry).Body, c.label)
			direct := e.Dispatch == "direct" && e.Target != ""
			if direct != c.direct {
				t.Fatalf("dispatch=%s target=%s evidence=%q candidates=%v, want direct=%v", e.Dispatch, e.Target, e.Evidence, e.Candidates, c.direct)
			}
			if !c.direct && e.Target != "" {
				t.Errorf("an unproved call must not carry a target: %s", e.Target)
			}
			if c.reason != "" && !strings.Contains(e.Evidence, "precision gate: "+c.reason) {
				t.Errorf("evidence %q lacks %q", e.Evidence, c.reason)
			}
			if c.candidate != "" && !hasCandidate(e.Candidates, c.candidate) {
				t.Errorf("candidates %v lack %q", e.Candidates, c.candidate)
			}
		})
	}
}

func hasCandidate(cands []string, selector string) bool {
	for _, id := range cands {
		if strings.HasSuffix(id, "::"+selector) {
			return true
		}
	}
	return false
}
