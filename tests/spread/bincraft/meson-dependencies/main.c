#include <math.h>
#include <stdio.h>
#include <yaml.h>

int main(void)
{
    yaml_parser_t parser;
    if (!yaml_parser_initialize(&parser))
        return 1;
    yaml_parser_delete(&parser);
    printf("hello from libyaml, sqrt(2)=%.3f\n", sqrt(2.0));
    return 0;
}
