import pytest
from python_add import add


@pytest.mark.golden_test("data/sum.yaml")
def test_add(golden):
    first = golden["first"]
    second = golden["second"]
    result = golden["result"]

    assert add(first, second) == result
