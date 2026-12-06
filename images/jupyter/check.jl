# The solvers of the course solve in Julia, or the build fails here and not
# in a student's notebook (plan of step 6, part 6f): the integer program of
# check.py with HiGHS, and the nonlinear one with Ipopt.
using JuMP, HiGHS, Ipopt
using IJulia # the kernel's package: precompiled too (the Dockerfile checks)

function check(name, value, want)
    println("$name: $value")
    abs(value - want) > 1e-6 && error("$name solved to $value, want $want")
end

m = Model(HiGHS.Optimizer)
set_silent(m)
@variable(m, 0 <= x <= 10, Int)
@variable(m, 0 <= y <= 10, Int)
@objective(m, Max, 5x + 4y)
@constraint(m, 6x + 4y <= 24)
@constraint(m, x + 2y <= 6)
optimize!(m)
check("JuMP highs", objective_value(m), 20)

n = Model(Ipopt.Optimizer)
set_silent(n)
@variable(n, z, start = 0.0)
@objective(n, Min, (z - 2)^2 + 1)
optimize!(n)
check("JuMP ipopt", objective_value(n), 1)
