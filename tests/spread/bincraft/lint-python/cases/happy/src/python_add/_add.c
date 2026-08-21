// Based on https://docs.python.org/3/extending/extending.html

#define PY_SSIZE_T_CLEAN
#include <Python.h>

static PyObject *
add(PyObject *self, PyObject *args)
{
    int v1, v2;
    long result;
    if (!PyArg_ParseTuple(args, "ii", &v1, &v2))
        return NULL;
    result = v1 + v2;
    return PyLong_FromLong(result);
}

static PyMethodDef add_methods[] = {
    {"add", add, METH_VARARGS, "Add two numbers."},
    {NULL, NULL, 0, NULL}
};

static struct PyModuleDef add_module = {
    .m_base = PyModuleDef_HEAD_INIT,
    .m_name = "_add",
    .m_size = 0,
    .m_methods = add_methods,
};

PyMODINIT_FUNC
PyInit__add(void)
{
    return PyModuleDef_Init(&add_module);
}
